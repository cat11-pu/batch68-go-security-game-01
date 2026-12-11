package task

import (
	"container/heap"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"
)

// ErrNotImplemented marks every operation whose behaviour still has to be
// supplied.
var ErrNotImplemented = errors.New("not implemented")

// Errors reported by the SCTP association guard.
var (
	ErrConfig               = errors.New("invalid association config")
	ErrArgument             = errors.New("invalid association argument")
	ErrUnknownInit          = errors.New("unknown INIT exchange")
	ErrDuplicateInit        = errors.New("INIT exchange already open")
	ErrInitLimit            = errors.New("INIT table full")
	ErrUnknownAssociation   = errors.New("unknown association")
	ErrDuplicateAssociation = errors.New("association already installed")
	ErrAssociationLimit     = errors.New("association table full")
	ErrUnknownCookie        = errors.New("unknown or malformed cookie")
	ErrDuplicateCookie      = errors.New("cookie already issued")
	ErrCookieLimit          = errors.New("cookie table full")
	ErrVerificationTag      = errors.New("verification tag is not the current tag")
	ErrAddressLimit         = errors.New("association carries too many addresses")
	ErrDuplicateAddress     = errors.New("address already registered")
	ErrUnknownAddress       = errors.New("address is not part of the association")
	ErrPrimaryAddress       = errors.New("primary address cannot be removed")
	ErrSnapshot             = errors.New("malformed association snapshot")
	ErrInvariant            = errors.New("association invariant violated")
)

// Config bounds one SCTP association guard. Every bound must be positive.
type Config struct {
	MaxAssociations int    // associations that may be installed at once
	MaxCookies      int    // cookies that may be outstanding at once
	MaxAddresses    int    // addresses one association may carry
	MaxTTL          uint64 // logical ticks a cookie or association may live
	MaxScan         int    // associations one expiry pass may inspect
}

// InitView reports one INIT exchange.
type InitView struct {
	AssocID   string
	ClientTag uint32
	CookieID  string
	Installed bool
	Revision  uint64
}

// CookieView reports one issued cookie.
type CookieView struct {
	CookieID  string
	AssocID   string
	ClientTag uint32
	ServerTag uint32
	IssuedAt  uint64
	ExpiresAt uint64
	Installed bool
	Expired   bool
	Revision  uint64
}

// AssocView reports one installed association.
type AssocView struct {
	AssocID   string
	ClientTag uint32
	ServerTag uint32
	Primary   string
	Addresses []string
	CreatedAt uint64
	Revision  uint64
}

// ChunkReceipt is the outcome of one accepted chunk.
type ChunkReceipt struct {
	AssocID  string
	Tag      uint32
	Payload  string
	Sent     bool
	Received bool
	Revision uint64
}

// CloseReport describes one accepted association close.
type CloseReport struct {
	AssocID   string
	Addresses int
	Cookies   int
	Revision  uint64
}

// ExpireReport describes one expiry pass.
type ExpireReport struct {
	Expired   int
	Cookies   int
	Remaining int
	Scanned   int
	Clock     uint64
	Revision  uint64
}

// AddressView reports one multi-homing address.
type AddressView struct {
	Address      string
	Associations int
	Primaries    int
	Revision     uint64
}

// ClockReport describes one accepted clock advance.
type ClockReport struct {
	Clock    uint64
	Expired  int
	Revision uint64
}

// QuotaView reports the live association and cookie usage.
type QuotaView struct {
	Associations int
	Limit        int
	Cookies      int
	CookieLimit  int
	Clock        uint64
}

// Summary reports the shape of the guard.
type Summary struct {
	Associations int
	Cookies      int
	Inits        int
	Addresses    int
	Revision     uint64
}

// Stats counts the activity of the guard.
type Stats struct {
	Associations int
	Cookies      int
	Inits        int
	Addresses    int
	Installs     int64
	Restarts     int64
	Sends        int64
	Receives     int64
	Closes       int64
	// Expires counts passes that removed at least one association or cookie.
	Expires      int64
	SweptCookies int64
	Rejected     int64
	Restores     int64
	Scanned      int
	Revision     uint64
}

// initRow keeps one INIT exchange until the association is installed.
type initRow struct {
	revision  uint64
	addrs     []string
	cookieID  string
	clientTag uint32
	installed bool
}

// cookieRow keeps one outstanding cookie for inspection and counting. The
// cookie handed to the caller also carries its own fields, so an install may be
// decided from the payload alone.
type cookieRow struct {
	assocID   string
	clientTag uint32
	serverTag uint32
	issuedAt  uint64
	expiresAt uint64
	revision  uint64
	installed bool
	expired   bool
}

// assocRow keeps one installed association, its current verification tag and
// the tags it has already retired.
type assocRow struct {
	clientTag uint32
	serverTag uint32
	retired   []uint32
	addrs     []string
	primary   string
	createdAt uint64
	expiresAt uint64
	revision  uint64
}

// addressTable keeps one address and its reference counts.
type addressTable struct {
	associations int32
	primaries    int32
	revision     uint64
}

// SCTPAssociations arbitrates the INIT exchange table, the association table and
// the multi-homing address table. The exchange side keeps the client tag and the
// cookie of every open INIT; the association side keeps the verification tag, the
// retired tags, the address set and the primary address; the address side keeps,
// for every address, the associations that name it. All sides share one
// association cap, one cookie budget, one address budget, one lifetime and one
// logical clock.
type SCTPAssociations struct {
	cfg Config

	mu               sync.Mutex
	revision         uint64
	clock            uint64
	inits            map[string]*initRow
	cookies          map[string]*cookieRow
	assocs           map[string]*assocRow
	addresses        map[string]*addressTable
	lastInit         InitView
	lastInstall      AssocView
	lastChunk        ChunkReceipt
	lastExpire       ExpireReport
	stats            Stats
	openInits        int
	liveCookies      int
	cookieCountClock uint64

	assocExpiry     map[uint64][]string
	cookieExpiry    map[uint64]*cookieExpiryBucket
	assocDeadlines  uint64Heap
	cookieDeadlines uint64Heap
}

// NewSCTPAssociations builds an empty guard with the given bounds. The logical
// clock starts at one.
func NewSCTPAssociations(cfg Config) *SCTPAssociations {
	return &SCTPAssociations{
		cfg:              cfg,
		clock:            1,
		cookieCountClock: 1,
		inits:            make(map[string]*initRow),
		cookies:          make(map[string]*cookieRow),
		assocs:           make(map[string]*assocRow),
		addresses:        make(map[string]*addressTable),
		assocExpiry:      make(map[uint64][]string),
		cookieExpiry:     make(map[uint64]*cookieExpiryBucket),
		assocDeadlines:   nil,
		cookieDeadlines:  nil,
	}
}

const snapshotMagic = "sctp-association-cookie/v1"

type uint64Heap []uint64

type cookieExpiryBucket struct {
	ids    []string
	active int
}

func (h uint64Heap) Len() int { return len(h) }

func (h uint64Heap) Less(i, j int) bool { return h[i] < h[j] }

func (h uint64Heap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }

func (h *uint64Heap) Push(value any) { *h = append(*h, value.(uint64)) }

func (h *uint64Heap) Pop() any {
	old := *h
	n := len(old)
	value := old[n-1]
	*h = old[:n-1]
	return value
}

type initRecord struct {
	AssocID   string   `json:"assocId"`
	ClientTag uint32   `json:"clientTag"`
	Addrs     []string `json:"addrs"`
	CookieID  string   `json:"cookieId"`
	Installed bool     `json:"installed"`
	Revision  uint64   `json:"revision"`
}

type cookieRecord struct {
	CookieID  string   `json:"cookieId"`
	AssocID   string   `json:"assocId"`
	ClientTag uint32   `json:"clientTag"`
	ServerTag uint32   `json:"serverTag"`
	Addrs     []string `json:"addrs"`
	IssuedAt  uint64   `json:"issuedAt"`
	ExpiresAt uint64   `json:"expiresAt"`
	Installed bool     `json:"installed"`
	Expired   bool     `json:"expired"`
	Revision  uint64   `json:"revision"`
}

type assocRecord struct {
	AssocID   string   `json:"assocId"`
	ClientTag uint32   `json:"clientTag"`
	ServerTag uint32   `json:"serverTag"`
	Retired   []uint32 `json:"retired"`
	Addrs     []string `json:"addrs"`
	Primary   string   `json:"primary"`
	CreatedAt uint64   `json:"createdAt"`
	ExpiresAt uint64   `json:"expiresAt"`
	Revision  uint64   `json:"revision"`
}

type addressRecord struct {
	Address      string `json:"address"`
	Associations int    `json:"associations"`
	Primaries    int    `json:"primaries"`
	Revision     uint64 `json:"revision"`
}

type snapshotDocument struct {
	Magic       string          `json:"magic"`
	Version     int             `json:"version"`
	Config      Config          `json:"config"`
	Revision    uint64          `json:"revision"`
	Clock       uint64          `json:"clock"`
	Inits       []initRecord    `json:"inits"`
	Cookies     []cookieRecord  `json:"cookies"`
	Assocs      []assocRecord   `json:"assocs"`
	Addresses   []addressRecord `json:"addresses"`
	LastInit    InitView        `json:"lastInit"`
	LastInstall AssocView       `json:"lastInstall"`
	LastChunk   ChunkReceipt    `json:"lastChunk"`
	LastExpire  ExpireReport    `json:"lastExpire"`
	Stats       Stats           `json:"stats"`
}

func validConfig(cfg Config) bool {
	return cfg.MaxAssociations > 0 &&
		cfg.MaxCookies > 0 &&
		cfg.MaxAddresses > 0 &&
		cfg.MaxTTL > 0 &&
		cfg.MaxScan > 0
}

func addTicks(base, ticks uint64) uint64 {
	if ticks > math.MaxUint64-base {
		return math.MaxUint64
	}
	return base + ticks
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneUint32s(values []uint32) []uint32 {
	if values == nil {
		return nil
	}
	return append([]uint32(nil), values...)
}

func (g *SCTPAssociations) bumpRevisionLocked() uint64 {
	g.revision++
	return g.revision
}

func (g *SCTPAssociations) rejectLocked(err error) error {
	g.stats.Rejected++
	return err
}

func cookieIsLive(row *cookieRow, now uint64) bool {
	return row != nil && !row.installed && !row.expired && now < row.expiresAt
}

func (g *SCTPAssociations) liveCookieCountLocked(now uint64) int {
	if now == g.cookieCountClock {
		return g.liveCookies
	}
	if now < g.cookieCountClock {
		count := 0
		for _, row := range g.cookies {
			if cookieIsLive(row, now) {
				count++
			}
		}
		return count
	}

	newlyDue := 0
	for deadline, bucket := range g.cookieExpiry {
		if deadline <= g.cookieCountClock || deadline > now {
			continue
		}
		newlyDue += bucket.active
	}
	g.liveCookies -= newlyDue
	if g.liveCookies < 0 {
		g.liveCookies = 0
	}
	g.cookieCountClock = now
	return g.liveCookies
}

func (g *SCTPAssociations) openInitCountLocked() int {
	return g.openInits
}

func initView(assocID string, row *initRow) InitView {
	return InitView{
		AssocID:   assocID,
		ClientTag: row.clientTag,
		CookieID:  row.cookieID,
		Installed: row.installed,
		Revision:  row.revision,
	}
}

func cookieView(cookieID string, row *cookieRow, now uint64) CookieView {
	return CookieView{
		CookieID:  cookieID,
		AssocID:   row.assocID,
		ClientTag: row.clientTag,
		ServerTag: row.serverTag,
		IssuedAt:  row.issuedAt,
		ExpiresAt: row.expiresAt,
		Installed: row.installed,
		Expired:   row.expired || now >= row.expiresAt,
		Revision:  row.revision,
	}
}

func assocView(assocID string, row *assocRow) AssocView {
	return AssocView{
		AssocID:   assocID,
		ClientTag: row.clientTag,
		ServerTag: row.serverTag,
		Primary:   row.primary,
		Addresses: cloneStrings(row.addrs),
		CreatedAt: row.createdAt,
		Revision:  row.revision,
	}
}

func (g *SCTPAssociations) addAssociationDeadlineLocked(deadline uint64, assocID string) {
	if _, exists := g.assocExpiry[deadline]; !exists {
		heap.Push(&g.assocDeadlines, deadline)
	}
	g.assocExpiry[deadline] = append(g.assocExpiry[deadline], assocID)
}

func (g *SCTPAssociations) addCookieDeadlineLocked(deadline uint64, cookieID string, active bool) {
	bucket := g.cookieExpiry[deadline]
	if bucket == nil {
		bucket = &cookieExpiryBucket{}
		g.cookieExpiry[deadline] = bucket
		heap.Push(&g.cookieDeadlines, deadline)
	}
	bucket.ids = append(bucket.ids, cookieID)
	if active {
		bucket.active++
	}
}

func (g *SCTPAssociations) rebuildExpiryIndexesLocked() {
	g.assocExpiry = make(map[uint64][]string)
	g.cookieExpiry = make(map[uint64]*cookieExpiryBucket)
	g.assocDeadlines = nil
	g.cookieDeadlines = nil
	for assocID, row := range g.assocs {
		g.addAssociationDeadlineLocked(row.expiresAt, assocID)
	}
	for cookieID, row := range g.cookies {
		if !row.expired {
			g.addCookieDeadlineLocked(row.expiresAt, cookieID, !row.installed)
		}
	}
}

func (g *SCTPAssociations) linkAddressesLocked(row *assocRow, revision uint64) {
	for _, address := range row.addrs {
		addrRow := g.addresses[address]
		if addrRow == nil {
			addrRow = &addressTable{}
			g.addresses[address] = addrRow
		}
		addrRow.associations++
		if address == row.primary {
			addrRow.primaries++
		}
		addrRow.revision = revision
	}
}

func (g *SCTPAssociations) unlinkAddressesLocked(row *assocRow, revision uint64) {
	for _, address := range row.addrs {
		addrRow := g.addresses[address]
		if addrRow == nil {
			continue
		}
		addrRow.associations--
		if address == row.primary {
			addrRow.primaries--
		}
		addrRow.revision = revision
		if addrRow.associations <= 0 {
			delete(g.addresses, address)
		}
	}
}

func (g *SCTPAssociations) removeAssociationLocked(assocID string, row *assocRow) int {
	g.unlinkAddressesLocked(row, g.revision)
	delete(g.assocs, assocID)

	liveCookies := 0
	if initRow := g.inits[assocID]; initRow != nil {
		if initRow.cookieID != "" {
			if cookie := g.cookies[initRow.cookieID]; cookie != nil {
				if cookieIsLive(cookie, g.clock) {
					liveCookies++
				}
				delete(g.cookies, initRow.cookieID)
			}
		}
		delete(g.inits, assocID)
	}
	return liveCookies
}

func (g *SCTPAssociations) currentStatsLocked() Stats {
	stats := g.stats
	stats.Associations = len(g.assocs)
	stats.Cookies = len(g.cookies)
	stats.Inits = len(g.inits)
	stats.Addresses = len(g.addresses)
	stats.Revision = g.revision
	return stats
}

func checkUniqueNonEmptyStrings(values []string) error {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value == "" {
			return fmt.Errorf("%w: empty address", ErrArgument)
		}
		if _, duplicate := seen[value]; duplicate {
			return fmt.Errorf("%w: duplicate address %q", ErrArgument, value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

func checkInvariants(cfg Config, now uint64, inits map[string]*initRow, cookies map[string]*cookieRow,
	assocs map[string]*assocRow, addresses map[string]*addressTable) error {
	if !validConfig(cfg) {
		return fmt.Errorf("%w: invalid configuration", ErrInvariant)
	}

	for id, row := range inits {
		if row == nil || id == "" || row.clientTag == 0 {
			return fmt.Errorf("%w: invalid INIT exchange %q", ErrInvariant, id)
		}
		if row.cookieID != "" {
			cookie := cookies[row.cookieID]
			if cookie == nil || cookie.assocID != id || cookie.clientTag != row.clientTag {
				return fmt.Errorf("%w: INIT %q links an invalid cookie", ErrInvariant, id)
			}
			if cookie.installed != row.installed {
				return fmt.Errorf("%w: INIT %q and cookie %q disagree", ErrInvariant, id, row.cookieID)
			}
			if !row.installed && (len(row.addrs) == 0 || checkUniqueNonEmptyStrings(row.addrs) != nil) {
				return fmt.Errorf("%w: invalid addresses for INIT %q", ErrInvariant, id)
			}
		}
		if row.installed {
			assoc := assocs[id]
			if assoc == nil || assoc.clientTag != row.clientTag {
				return fmt.Errorf("%w: installed INIT %q has no matching association", ErrInvariant, id)
			}
		} else if len(row.addrs) == 0 || checkUniqueNonEmptyStrings(row.addrs) != nil {
			return fmt.Errorf("%w: invalid addresses for INIT %q", ErrInvariant, id)
		}
	}

	for id, cookie := range cookies {
		if cookie == nil || cookie.assocID == "" {
			return fmt.Errorf("%w: invalid cookie %q", ErrInvariant, id)
		}
		if cookie.clientTag == 0 || cookie.serverTag == 0 || cookie.issuedAt > cookie.expiresAt {
			return fmt.Errorf("%w: invalid cookie tags or lifetime %q", ErrInvariant, id)
		}
		assoc := assocs[cookie.assocID]
		if cookie.installed {
			tagStillKnown := assoc != nil && (assoc.serverTag == cookie.serverTag || slices.Contains(assoc.retired, cookie.serverTag))
			if assoc == nil || assoc.clientTag != cookie.clientTag || !tagStillKnown {
				return fmt.Errorf("%w: installed cookie %q has no matching association", ErrInvariant, id)
			}
			initRow := inits[cookie.assocID]
			if initRow == nil || !initRow.installed || initRow.cookieID != id {
				return fmt.Errorf("%w: installed cookie %q has no matching INIT", ErrInvariant, id)
			}
		} else if assoc != nil {
			return fmt.Errorf("%w: unused cookie %q has an association", ErrInvariant, id)
		} else {
			initRow := inits[cookie.assocID]
			if initRow == nil || initRow.cookieID != id || initRow.installed ||
				len(initRow.addrs) == 0 || checkUniqueNonEmptyStrings(initRow.addrs) != nil {
				return fmt.Errorf("%w: unused cookie %q has invalid INIT addresses", ErrInvariant, id)
			}
		}
	}

	referenceCounts := make(map[string]int)
	primaryCounts := make(map[string]int)
	pendingAddresses := make(map[string]struct{})
	for _, initRow := range inits {
		if !initRow.installed {
			for _, address := range initRow.addrs {
				pendingAddresses[address] = struct{}{}
			}
		}
	}
	for id, assoc := range assocs {
		if assoc == nil || id == "" || assoc.clientTag == 0 || assoc.serverTag == 0 {
			return fmt.Errorf("%w: invalid association %q", ErrInvariant, id)
		}
		if len(assoc.addrs) == 0 || checkUniqueNonEmptyStrings(assoc.addrs) != nil {
			return fmt.Errorf("%w: invalid association addresses %q", ErrInvariant, id)
		}
		if assoc.primary == "" || !slices.Contains(assoc.addrs, assoc.primary) {
			return fmt.Errorf("%w: primary address for %q is absent", ErrInvariant, id)
		}
		if assoc.expiresAt < assoc.createdAt {
			return fmt.Errorf("%w: association %q has an invalid lifetime", ErrInvariant, id)
		}
		retired := make(map[uint32]struct{}, len(assoc.retired))
		for _, tag := range assoc.retired {
			if tag == 0 || tag == assoc.serverTag {
				return fmt.Errorf("%w: association %q has an invalid retired tag", ErrInvariant, id)
			}
			if _, duplicate := retired[tag]; duplicate {
				return fmt.Errorf("%w: association %q duplicates retired tag %d", ErrInvariant, id, tag)
			}
			retired[tag] = struct{}{}
		}
		for _, address := range assoc.addrs {
			referenceCounts[address]++
			if address == assoc.primary {
				primaryCounts[address]++
			}
		}
	}

	for address, references := range referenceCounts {
		row := addresses[address]
		if row == nil {
			return fmt.Errorf("%w: missing address table row %q", ErrInvariant, address)
		}
		if int(row.associations) != references || int(row.primaries) != primaryCounts[address] {
			return fmt.Errorf("%w: address %q counts disagree", ErrInvariant, address)
		}
	}
	for address, row := range addresses {
		if row == nil {
			return fmt.Errorf("%w: stale address row %q", ErrInvariant, address)
		}
		if row.associations <= 0 {
			if row.associations != 0 || row.primaries != 0 {
				return fmt.Errorf("%w: address %q counts disagree", ErrInvariant, address)
			}
			if _, pending := pendingAddresses[address]; !pending {
				return fmt.Errorf("%w: stale address row %q", ErrInvariant, address)
			}
			continue
		}
		if _, referenced := referenceCounts[address]; !referenced {
			return fmt.Errorf("%w: unreferenced address row %q", ErrInvariant, address)
		}
	}

	if len(assocs) > cfg.MaxAssociations {
		return fmt.Errorf("%w: association quota exceeded", ErrInvariant)
	}
	liveCookies := 0
	for _, cookie := range cookies {
		if cookieIsLive(cookie, now) {
			liveCookies++
		}
	}
	if liveCookies > cfg.MaxCookies {
		return fmt.Errorf("%w: cookie quota exceeded", ErrInvariant)
	}
	return nil
}

// Config returns the bounds the guard was built with.
func (g *SCTPAssociations) Config() Config {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Configure replaces the bounds used by later operations.
func (g *SCTPAssociations) Configure(cfg Config) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validConfig(cfg) {
		return g.rejectLocked(ErrConfig)
	}
	if cfg.MaxAssociations < len(g.assocs) {
		return g.rejectLocked(fmt.Errorf("%w: cannot shrink association limit below %d", ErrConfig, len(g.assocs)))
	}
	if cfg.MaxCookies < g.liveCookieCountLocked(g.clock) {
		return g.rejectLocked(fmt.Errorf("%w: cannot shrink cookie limit below %d", ErrConfig, g.liveCookieCountLocked(g.clock)))
	}
	g.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (g *SCTPAssociations) Generation() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.revision
}

// Clock reports the current logical clock.
func (g *SCTPAssociations) Clock() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.clock
}

// AdvanceClock moves the logical clock forward.
func (g *SCTPAssociations) AdvanceClock(ticks uint64) (ClockReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if ticks == 0 {
		return ClockReport{}, g.rejectLocked(ErrArgument)
	}
	g.clock = addTicks(g.clock, ticks)
	g.liveCookieCountLocked(g.clock)
	expired := 0
	for _, row := range g.assocs {
		if row.expiresAt <= g.clock {
			expired++
		}
	}
	for _, row := range g.cookies {
		if !row.installed && !row.expired && row.expiresAt <= g.clock {
			expired++
		}
	}
	revision := g.bumpRevisionLocked()
	return ClockReport{Clock: g.clock, Expired: expired, Revision: revision}, nil
}

// SendInit opens one INIT exchange.
func (g *SCTPAssociations) SendInit(assocID string, clientTag uint32, addrs ...string) (InitView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if assocID == "" || clientTag == 0 || len(addrs) == 0 {
		return InitView{}, g.rejectLocked(ErrArgument)
	}
	if err := checkUniqueNonEmptyStrings(addrs); err != nil {
		return InitView{}, g.rejectLocked(err)
	}
	if len(addrs) > g.cfg.MaxAddresses {
		return InitView{}, g.rejectLocked(ErrArgument)
	}
	if _, exists := g.assocs[assocID]; exists {
		return InitView{}, g.rejectLocked(ErrDuplicateAssociation)
	}
	if _, exists := g.inits[assocID]; exists {
		return InitView{}, g.rejectLocked(ErrDuplicateInit)
	}

	revision := g.bumpRevisionLocked()
	row := &initRow{
		clientTag: clientTag,
		addrs:     cloneStrings(addrs),
		revision:  revision,
	}
	g.inits[assocID] = row
	g.openInits++
	for _, address := range row.addrs {
		if _, exists := g.addresses[address]; !exists {
			g.addresses[address] = &addressTable{revision: revision}
		}
	}
	return initView(assocID, row), nil
}

// Init reports one INIT exchange.
func (g *SCTPAssociations) Init(assocID string) (InitView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.inits[assocID]
	if !ok {
		return InitView{}, false
	}
	return initView(assocID, row), true
}

// Inits lists open INIT exchanges.
func (g *SCTPAssociations) Inits() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, g.openInitCountLocked())
	for id, row := range g.inits {
		if !row.installed {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// InitCount reports open INIT exchanges.
func (g *SCTPAssociations) InitCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.openInitCountLocked()
}

// ReceiveInitAck issues one lifetime-bound cookie.
func (g *SCTPAssociations) ReceiveInitAck(assocID string, serverTag uint32) (CookieView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if serverTag == 0 {
		return CookieView{}, g.rejectLocked(ErrVerificationTag)
	}
	initRow, ok := g.inits[assocID]
	if !ok {
		return CookieView{}, g.rejectLocked(ErrUnknownInit)
	}
	if initRow.cookieID != "" {
		return CookieView{}, g.rejectLocked(ErrDuplicateCookie)
	}
	if g.liveCookieCountLocked(g.clock) >= g.cfg.MaxCookies {
		return CookieView{}, g.rejectLocked(ErrCookieLimit)
	}

	revision := g.bumpRevisionLocked()
	issuedAt := g.clock
	expiresAt := addTicks(issuedAt, g.cfg.MaxTTL)
	cookieID := fmt.Sprintf("c%x", revision)
	row := &cookieRow{
		assocID:   assocID,
		clientTag: initRow.clientTag,
		serverTag: serverTag,
		issuedAt:  issuedAt,
		expiresAt: expiresAt,
		revision:  revision,
	}
	g.cookies[cookieID] = row
	initRow.cookieID = cookieID
	initRow.revision = revision
	if cookieIsLive(row, g.clock) {
		g.liveCookies++
	}
	g.addCookieDeadlineLocked(expiresAt, cookieID, true)
	return cookieView(cookieID, row, g.clock), nil
}

// Cookie reports one issued cookie.
func (g *SCTPAssociations) Cookie(cookieID string) (CookieView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.cookies[cookieID]
	if !ok {
		return CookieView{}, false
	}
	return cookieView(cookieID, row, g.clock), true
}

// Cookies lists live outstanding cookies in issue order.
func (g *SCTPAssociations) Cookies() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	type cookieEntry struct {
		cookieID string
		row      *cookieRow
	}
	entries := make([]cookieEntry, 0, g.liveCookieCountLocked(g.clock))
	for cookieID, row := range g.cookies {
		if cookieIsLive(row, g.clock) {
			entries = append(entries, cookieEntry{cookieID: cookieID, row: row})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].row.revision < entries[j].row.revision })
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.cookieID)
	}
	return ids
}

// CookieCount reports live outstanding cookies.
func (g *SCTPAssociations) CookieCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.liveCookieCountLocked(g.clock)
}

// InstallAssociation consumes one cookie exactly once.
func (g *SCTPAssociations) InstallAssociation(cookieID string, serverTag uint32) (AssocView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	cookie := g.cookies[cookieID]
	if cookie == nil {
		return AssocView{}, g.rejectLocked(ErrUnknownCookie)
	}
	if cookie.expired || g.clock >= cookie.expiresAt {
		return AssocView{}, g.rejectLocked(ErrUnknownCookie)
	}
	if serverTag == 0 || serverTag != cookie.serverTag {
		return AssocView{}, g.rejectLocked(ErrVerificationTag)
	}
	if cookie.installed {
		return AssocView{}, g.rejectLocked(ErrDuplicateCookie)
	}
	if _, exists := g.assocs[cookie.assocID]; exists {
		return AssocView{}, g.rejectLocked(ErrDuplicateAssociation)
	}
	initRow := g.inits[cookie.assocID]
	if initRow == nil || initRow.cookieID != cookieID || initRow.installed {
		return AssocView{}, g.rejectLocked(ErrUnknownCookie)
	}
	addresses := initRow.addrs
	if len(addresses) > g.cfg.MaxAddresses {
		return AssocView{}, g.rejectLocked(ErrAddressLimit)
	}
	if len(g.assocs) >= g.cfg.MaxAssociations {
		return AssocView{}, g.rejectLocked(ErrAssociationLimit)
	}
	if err := checkUniqueNonEmptyStrings(addresses); err != nil {
		return AssocView{}, g.rejectLocked(ErrUnknownCookie)
	}
	if len(addresses) == 0 {
		return AssocView{}, g.rejectLocked(ErrUnknownCookie)
	}

	revision := g.bumpRevisionLocked()
	association := &assocRow{
		clientTag: cookie.clientTag,
		serverTag: cookie.serverTag,
		addrs:     addresses,
		primary:   addresses[0],
		createdAt: g.clock,
		expiresAt: addTicks(g.clock, g.cfg.MaxTTL),
		revision:  revision,
	}
	g.assocs[cookie.assocID] = association
	cookie.installed = true
	cookie.revision = revision
	initRow.installed = true
	initRow.revision = revision
	g.liveCookies--
	g.openInits--
	initRow.addrs = nil
	if bucket := g.cookieExpiry[cookie.expiresAt]; bucket != nil && bucket.active > 0 {
		bucket.active--
	}
	g.linkAddressesLocked(association, revision)
	g.addAssociationDeadlineLocked(association.expiresAt, cookie.assocID)
	view := assocView(cookie.assocID, association)
	g.lastInstall = view
	g.stats.Installs++
	return view, nil
}

// Association reports one installed association.
func (g *SCTPAssociations) Association(assocID string) (AssocView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.assocs[assocID]
	if !ok {
		return AssocView{}, false
	}
	return assocView(assocID, row), true
}

// Associations lists association identifiers.
func (g *SCTPAssociations) Associations() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, len(g.assocs))
	for id := range g.assocs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// AssociationCount reports installed associations.
func (g *SCTPAssociations) AssociationCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.assocs)
}

// RestartAssociation rotates the current verification tag.
func (g *SCTPAssociations) RestartAssociation(assocID string, observedTag, newTag uint32) (AssocView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.assocs[assocID]
	if !ok {
		return AssocView{}, g.rejectLocked(ErrUnknownAssociation)
	}
	if newTag == 0 || observedTag != row.serverTag || newTag == observedTag {
		return AssocView{}, g.rejectLocked(ErrVerificationTag)
	}
	for _, retiredTag := range row.retired {
		if retiredTag == newTag {
			return AssocView{}, g.rejectLocked(ErrVerificationTag)
		}
	}

	revision := g.bumpRevisionLocked()
	row.retired = append(row.retired, row.serverTag)
	row.serverTag = newTag
	row.revision = revision
	g.stats.Restarts++
	return assocView(assocID, row), nil
}

func (g *SCTPAssociations) transferChunk(assocID string, tag uint32, payload string, sent bool) (ChunkReceipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.assocs[assocID]
	if !ok {
		return ChunkReceipt{}, g.rejectLocked(ErrUnknownAssociation)
	}
	if tag == 0 || tag != row.serverTag {
		return ChunkReceipt{}, g.rejectLocked(ErrVerificationTag)
	}
	if payload == "" {
		return ChunkReceipt{}, g.rejectLocked(ErrArgument)
	}

	revision := g.bumpRevisionLocked()
	if sent {
		g.stats.Sends++
	} else {
		g.stats.Receives++
	}
	receipt := ChunkReceipt{
		AssocID:  assocID,
		Tag:      tag,
		Payload:  payload,
		Sent:     sent,
		Received: !sent,
		Revision: revision,
	}
	g.lastChunk = receipt
	row.revision = revision
	return receipt, nil
}

// SendChunk accepts one outbound chunk.
func (g *SCTPAssociations) SendChunk(assocID string, tag uint32, payload string) (ChunkReceipt, error) {
	return g.transferChunk(assocID, tag, payload, true)
}

// ReceiveChunk accepts one inbound chunk.
func (g *SCTPAssociations) ReceiveChunk(assocID string, tag uint32, payload string) (ChunkReceipt, error) {
	return g.transferChunk(assocID, tag, payload, false)
}

// AddAddress adds one address to an association.
func (g *SCTPAssociations) AddAddress(assocID, address string) (AssocView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.assocs[assocID]
	if !ok {
		return AssocView{}, g.rejectLocked(ErrUnknownAssociation)
	}
	if address == "" {
		return AssocView{}, g.rejectLocked(ErrArgument)
	}
	if slices.Contains(row.addrs, address) {
		return AssocView{}, g.rejectLocked(ErrDuplicateAddress)
	}
	if len(row.addrs) >= g.cfg.MaxAddresses {
		return AssocView{}, g.rejectLocked(ErrAddressLimit)
	}

	revision := g.bumpRevisionLocked()
	row.addrs = append(row.addrs, address)
	addrRow := g.addresses[address]
	if addrRow == nil {
		addrRow = &addressTable{}
		g.addresses[address] = addrRow
	}
	addrRow.associations++
	addrRow.revision = revision
	row.revision = revision
	return assocView(assocID, row), nil
}

// RemoveAddress removes one non-primary address.
func (g *SCTPAssociations) RemoveAddress(assocID, address string) (AssocView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.assocs[assocID]
	if !ok {
		return AssocView{}, g.rejectLocked(ErrUnknownAssociation)
	}
	if address == "" {
		return AssocView{}, g.rejectLocked(ErrArgument)
	}
	index := slices.Index(row.addrs, address)
	if index < 0 {
		return AssocView{}, g.rejectLocked(ErrUnknownAddress)
	}
	if address == row.primary {
		return AssocView{}, g.rejectLocked(ErrPrimaryAddress)
	}

	revision := g.bumpRevisionLocked()
	row.addrs = slices.Delete(row.addrs, index, index+1)
	addrRow := g.addresses[address]
	if addrRow != nil {
		addrRow.associations--
		addrRow.revision = revision
		if addrRow.associations <= 0 {
			delete(g.addresses, address)
		}
	}
	row.revision = revision
	return assocView(assocID, row), nil
}

// SetPrimaryAddress changes the primary address.
func (g *SCTPAssociations) SetPrimaryAddress(assocID, address string) (AssocView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.assocs[assocID]
	if !ok {
		return AssocView{}, g.rejectLocked(ErrUnknownAssociation)
	}
	if address == "" {
		return AssocView{}, g.rejectLocked(ErrArgument)
	}
	if !slices.Contains(row.addrs, address) {
		return AssocView{}, g.rejectLocked(ErrUnknownAddress)
	}

	revision := g.bumpRevisionLocked()
	if row.primary != address {
		oldRow := g.addresses[row.primary]
		if oldRow != nil {
			oldRow.primaries--
			oldRow.revision = revision
		}
		newRow := g.addresses[address]
		if newRow != nil {
			newRow.primaries++
			newRow.revision = revision
		}
		row.primary = address
	}
	row.revision = revision
	return assocView(assocID, row), nil
}

// Address reports one address record.
func (g *SCTPAssociations) Address(address string) (AddressView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.addresses[address]
	if !ok {
		return AddressView{}, false
	}
	return AddressView{
		Address:      address,
		Associations: int(row.associations),
		Primaries:    int(row.primaries),
		Revision:     row.revision,
	}, true
}

// Addresses lists registered addresses.
func (g *SCTPAssociations) Addresses() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	ids := make([]string, 0, len(g.addresses))
	for address := range g.addresses {
		ids = append(ids, address)
	}
	sort.Strings(ids)
	return ids
}

// AddressCount reports registered addresses.
func (g *SCTPAssociations) AddressCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.addresses)
}

// CloseAssociation removes one association and all linked state.
func (g *SCTPAssociations) CloseAssociation(assocID string) (CloseReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	row, ok := g.assocs[assocID]
	if !ok {
		return CloseReport{}, g.rejectLocked(ErrUnknownAssociation)
	}
	addressCount := len(row.addrs)
	cookieCount := g.removeAssociationLocked(assocID, row)
	revision := g.bumpRevisionLocked()
	g.stats.Closes++
	return CloseReport{AssocID: assocID, Addresses: addressCount, Cookies: cookieCount, Revision: revision}, nil
}

// ExpireAssociations sweeps due associations and outstanding cookies.
func (g *SCTPAssociations) ExpireAssociations() (ExpireReport, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.clock
	g.liveCookieCountLocked(now)
	report := ExpireReport{Clock: now, Revision: g.revision}
	scanLimit := g.cfg.MaxScan
	if scanLimit <= 0 {
		scanLimit = 64
	}

	scanned := 0
	expiredAssociations := 0
	for scanned < scanLimit && g.assocDeadlines.Len() > 0 && g.assocDeadlines[0] <= now {
		deadline := g.assocDeadlines[0]
		ids := g.assocExpiry[deadline]
		if len(ids) == 0 {
			heap.Pop(&g.assocDeadlines)
			delete(g.assocExpiry, deadline)
			continue
		}
		processed := 0
		for processed < len(ids) && scanned < scanLimit {
			assocID := ids[processed]
			processed++
			scanned++
			row := g.assocs[assocID]
			if row != nil && row.expiresAt <= now {
				g.removeAssociationLocked(assocID, row)
				expiredAssociations++
			}
		}
		if processed < len(ids) {
			g.assocExpiry[deadline] = ids[processed:]
			break
		}
		delete(g.assocExpiry, deadline)
		heap.Pop(&g.assocDeadlines)
	}

	sweptCookies := 0
	cookieScanned := 0
	cookieScanBudget := scanLimit - scanned
	for cookieScanned < cookieScanBudget && g.cookieDeadlines.Len() > 0 && g.cookieDeadlines[0] <= now {
		deadline := g.cookieDeadlines[0]
		bucket := g.cookieExpiry[deadline]
		if bucket == nil {
			heap.Pop(&g.cookieDeadlines)
			delete(g.cookieExpiry, deadline)
			continue
		}
		if bucket.active == 0 {
			delete(g.cookieExpiry, deadline)
			heap.Pop(&g.cookieDeadlines)
			continue
		}
		processed := 0
		for processed < len(bucket.ids) && cookieScanned < cookieScanBudget {
			cookieID := bucket.ids[processed]
			processed++
			cookieScanned++
			cookie := g.cookies[cookieID]
			if cookie == nil || cookie.installed || cookie.expired || cookie.expiresAt > now {
				continue
			}
			cookie.expired = true
			sweptCookies++
			if bucket.active > 0 {
				bucket.active--
			}
		}
		if processed < len(bucket.ids) {
			bucket.ids = bucket.ids[processed:]
			break
		}
		delete(g.cookieExpiry, deadline)
		heap.Pop(&g.cookieDeadlines)
	}

	report.Expired = expiredAssociations
	report.Cookies = sweptCookies
	report.Remaining = len(g.assocs)
	report.Scanned = scanned
	if expiredAssociations > 0 || sweptCookies > 0 {
		report.Revision = g.bumpRevisionLocked()
		g.stats.Expires++
		g.stats.SweptCookies += int64(sweptCookies)
	}
	g.stats.Scanned = scanned
	g.lastExpire = report
	return report, nil
}

// Snapshot exports the whole guard as opaque JSON bytes.
func (g *SCTPAssociations) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc := snapshotDocument{
		Magic:       snapshotMagic,
		Version:     1,
		Config:      g.cfg,
		Revision:    g.revision,
		Clock:       g.clock,
		LastInit:    g.lastInit,
		LastInstall: g.lastInstall,
		LastChunk:   g.lastChunk,
		LastExpire:  g.lastExpire,
		Stats:       g.currentStatsLocked(),
	}
	doc.LastInstall.Addresses = cloneStrings(g.lastInstall.Addresses)

	for assocID, row := range g.inits {
		doc.Inits = append(doc.Inits, initRecord{
			AssocID:   assocID,
			ClientTag: row.clientTag,
			Addrs:     cloneStrings(row.addrs),
			CookieID:  row.cookieID,
			Installed: row.installed,
			Revision:  row.revision,
		})
	}
	for cookieID, row := range g.cookies {
		var cookieAddresses []string
		if initRow := g.inits[row.assocID]; initRow != nil && !row.installed {
			cookieAddresses = cloneStrings(initRow.addrs)
		}
		doc.Cookies = append(doc.Cookies, cookieRecord{
			CookieID:  cookieID,
			AssocID:   row.assocID,
			ClientTag: row.clientTag,
			ServerTag: row.serverTag,
			Addrs:     cookieAddresses,
			IssuedAt:  row.issuedAt,
			ExpiresAt: row.expiresAt,
			Installed: row.installed,
			Expired:   row.expired,
			Revision:  row.revision,
		})
	}
	for assocID, row := range g.assocs {
		doc.Assocs = append(doc.Assocs, assocRecord{
			AssocID:   assocID,
			ClientTag: row.clientTag,
			ServerTag: row.serverTag,
			Retired:   cloneUint32s(row.retired),
			Addrs:     cloneStrings(row.addrs),
			Primary:   row.primary,
			CreatedAt: row.createdAt,
			ExpiresAt: row.expiresAt,
			Revision:  row.revision,
		})
	}
	for address, row := range g.addresses {
		doc.Addresses = append(doc.Addresses, addressRecord{
			Address:      address,
			Associations: int(row.associations),
			Primaries:    int(row.primaries),
			Revision:     row.revision,
		})
	}
	sort.Slice(doc.Inits, func(i, j int) bool { return doc.Inits[i].AssocID < doc.Inits[j].AssocID })
	sort.Slice(doc.Cookies, func(i, j int) bool { return doc.Cookies[i].CookieID < doc.Cookies[j].CookieID })
	sort.Slice(doc.Assocs, func(i, j int) bool { return doc.Assocs[i].AssocID < doc.Assocs[j].AssocID })
	sort.Slice(doc.Addresses, func(i, j int) bool { return doc.Addresses[i].Address < doc.Addresses[j].Address })

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole guard from a snapshot.
func (g *SCTPAssociations) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil || doc.Magic != snapshotMagic || doc.Version != 1 {
		g.stats.Rejected++
		return fmt.Errorf("%w: malformed snapshot payload", ErrSnapshot)
	}

	inits := make(map[string]*initRow, len(doc.Inits))
	for _, record := range doc.Inits {
		if record.AssocID == "" {
			g.stats.Rejected++
			return fmt.Errorf("%w: empty INIT identifier", ErrSnapshot)
		}
		if _, duplicate := inits[record.AssocID]; duplicate {
			g.stats.Rejected++
			return fmt.Errorf("%w: duplicate INIT %q", ErrSnapshot, record.AssocID)
		}
		inits[record.AssocID] = &initRow{
			clientTag: record.ClientTag,
			addrs:     cloneStrings(record.Addrs),
			cookieID:  record.CookieID,
			installed: record.Installed,
			revision:  record.Revision,
		}
	}

	cookies := make(map[string]*cookieRow, len(doc.Cookies))
	for _, record := range doc.Cookies {
		if record.CookieID == "" {
			g.stats.Rejected++
			return fmt.Errorf("%w: empty cookie identifier", ErrSnapshot)
		}
		if _, duplicate := cookies[record.CookieID]; duplicate {
			g.stats.Rejected++
			return fmt.Errorf("%w: duplicate cookie %q", ErrSnapshot, record.CookieID)
		}
		cookies[record.CookieID] = &cookieRow{
			assocID:   record.AssocID,
			clientTag: record.ClientTag,
			serverTag: record.ServerTag,
			issuedAt:  record.IssuedAt,
			expiresAt: record.ExpiresAt,
			installed: record.Installed,
			expired:   record.Expired,
			revision:  record.Revision,
		}
	}

	assocs := make(map[string]*assocRow, len(doc.Assocs))
	for _, record := range doc.Assocs {
		if record.AssocID == "" {
			g.stats.Rejected++
			return fmt.Errorf("%w: empty association identifier", ErrSnapshot)
		}
		if _, duplicate := assocs[record.AssocID]; duplicate {
			g.stats.Rejected++
			return fmt.Errorf("%w: duplicate association %q", ErrSnapshot, record.AssocID)
		}
		assocs[record.AssocID] = &assocRow{
			clientTag: record.ClientTag,
			serverTag: record.ServerTag,
			retired:   cloneUint32s(record.Retired),
			addrs:     cloneStrings(record.Addrs),
			primary:   record.Primary,
			createdAt: record.CreatedAt,
			expiresAt: record.ExpiresAt,
			revision:  record.Revision,
		}
	}

	addresses := make(map[string]*addressTable, len(doc.Addresses))
	for _, record := range doc.Addresses {
		if record.Address == "" {
			g.stats.Rejected++
			return fmt.Errorf("%w: empty address", ErrSnapshot)
		}
		if _, duplicate := addresses[record.Address]; duplicate {
			g.stats.Rejected++
			return fmt.Errorf("%w: duplicate address %q", ErrSnapshot, record.Address)
		}
		addresses[record.Address] = &addressTable{
			associations: int32(record.Associations),
			primaries:    int32(record.Primaries),
			revision:     record.Revision,
		}
	}

	if err := checkInvariants(doc.Config, doc.Clock, inits, cookies, assocs, addresses); err != nil {
		g.stats.Rejected++
		return fmt.Errorf("%w: %v", ErrSnapshot, err)
	}

	g.cfg = doc.Config
	g.revision = doc.Revision
	g.clock = doc.Clock
	g.inits = inits
	g.cookies = cookies
	g.assocs = assocs
	g.addresses = addresses
	g.lastInit = doc.LastInit
	g.lastInstall = doc.LastInstall
	g.lastChunk = doc.LastChunk
	g.lastExpire = doc.LastExpire
	g.stats = doc.Stats
	g.stats.Restores++
	g.openInits = 0
	g.liveCookies = 0
	for _, row := range inits {
		if !row.installed {
			g.openInits++
		}
	}
	for _, row := range cookies {
		if cookieIsLive(row, doc.Clock) {
			g.liveCookies++
		}
	}
	g.cookieCountClock = doc.Clock
	g.rebuildExpiryIndexesLocked()
	return nil
}

// Validate checks internal reconciliation.
func (g *SCTPAssociations) Validate() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return checkInvariants(g.cfg, g.clock, g.inits, g.cookies, g.assocs, g.addresses)
}

// Summary reports the shape of the guard.
func (g *SCTPAssociations) Summary() Summary {
	g.mu.Lock()
	defer g.mu.Unlock()
	return Summary{
		Associations: len(g.assocs),
		Cookies:      g.liveCookieCountLocked(g.clock),
		Inits:        g.openInitCountLocked(),
		Addresses:    len(g.addresses),
		Revision:     g.revision,
	}
}

// Stats reports counters and current table gauges.
func (g *SCTPAssociations) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.currentStatsLocked()
}

// LastInit reports the most recent accepted INIT.
func (g *SCTPAssociations) LastInit() InitView {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastInit
}

// LastInstall reports the most recent accepted install.
func (g *SCTPAssociations) LastInstall() AssocView {
	g.mu.Lock()
	defer g.mu.Unlock()
	view := g.lastInstall
	view.Addresses = cloneStrings(g.lastInstall.Addresses)
	return view
}

// LastChunk reports the most recent accepted chunk.
func (g *SCTPAssociations) LastChunk() ChunkReceipt {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastChunk
}

// LastExpire reports the most recent expiry pass.
func (g *SCTPAssociations) LastExpire() ExpireReport {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastExpire
}

// Quota reports live quotas and the logical clock.
func (g *SCTPAssociations) Quota() QuotaView {
	g.mu.Lock()
	defer g.mu.Unlock()
	return QuotaView{
		Associations: len(g.assocs),
		Limit:        g.cfg.MaxAssociations,
		Cookies:      g.liveCookieCountLocked(g.clock),
		CookieLimit:  g.cfg.MaxCookies,
		Clock:        g.clock,
	}
}

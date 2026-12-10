package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the IDE link encryption ledger.
var (
	ErrConfig           = errors.New("invalid ide link config")
	ErrArgument         = errors.New("invalid ide link argument")
	ErrUnknownLink      = errors.New("unknown ide link")
	ErrDuplicateLink    = errors.New("ide link already registered")
	ErrLinkLimit        = errors.New("ide link table full")
	ErrUnknownKey       = errors.New("unknown ide key generation")
	ErrDuplicateKey     = errors.New("ide key generation already installed")
	ErrKeyOrder         = errors.New("key generation must advance one step")
	ErrKeyHistory       = errors.New("ide key history full")
	ErrKeySealed        = errors.New("ide key generation sealed")
	ErrKeyStale         = errors.New("key generation is below the link policy")
	ErrUnknownSession   = errors.New("unknown ide session")
	ErrDuplicateSession = errors.New("ide session already established")
	ErrSessionLimit     = errors.New("session table full")
	ErrSessionClosed    = errors.New("ide session closed")
	ErrReplay           = errors.New("frame sequence already received")
	ErrReplayWindow     = errors.New("frame sequence outside the replay window")
	ErrUnknownTicket    = errors.New("unknown seal ticket")
	ErrDuplicateTicket  = errors.New("link already has a pending seal")
	ErrTicketClosed     = errors.New("seal ticket already closed")
	ErrPolicy           = errors.New("snapshot is older than the link policy")
	ErrSnapshot         = errors.New("malformed ide link snapshot")
	ErrInvariant        = errors.New("ide link ledger invariant violated")
)

// Config bounds one IDE link encryption ledger. Every bound must be positive.
type Config struct {
	MaxLinks           int // ide links that may be registered at once
	MaxSessionsPerLink int // sessions one link may carry at once
	MaxKeyHistory      int // key generations one link may hold at once
	ReplayWindow       int // frame sequences remembered per session
	MaxScan            int // entries one operation may inspect
}

// LinkView reports one IDE link and its policy floor.
type LinkView struct {
	Link     string
	KeyGen   uint64 // current key generation, also the policy floor
	Keys     int
	Sessions int
	Sealed   int
}

// KeyView reports one key generation of a link.
type KeyView struct {
	Link     string
	KeyGen   uint64
	Bytes    int32
	Sealed   bool
	Sessions int
}

// SessionView reports one established IDE session.
type SessionView struct {
	Session  string
	Link     string
	KeyGen   uint64
	Highest  uint64
	Received int
	Active   bool
}

// WindowView reports the replay window of one session.
type WindowView struct {
	Session  string
	Highest  uint64
	Floor    uint64
	Received int
}

// DecryptReceipt is the outcome of one accepted frame.
type DecryptReceipt struct {
	Link     string
	Session  string
	Seq      uint64
	KeyGen   uint64
	Highest  uint64
	Received int
	Scanned  int
	Revision uint64
}

// SealTicket is one open key-generation seal.
type SealTicket struct {
	Ticket   string
	Link     string
	KeyGen   uint64
	Sessions int
}

// SealReport describes one committed seal.
type SealReport struct {
	Link     string
	Ticket   string
	KeyGen   uint64
	Sessions int
	Sealed   int
	Scanned  int
	Revision uint64
}

// RetireReport describes one retired key generation.
type RetireReport struct {
	Link     string
	KeyGen   uint64
	Sessions int
	Closed   int
	Scanned  int
	Revision uint64
}

// CloseReport describes one closed session.
type CloseReport struct {
	Session  string
	Link     string
	KeyGen   uint64
	Sessions int
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Links    int
	Keys     int
	Sessions int
	Windows  int
	Sealed   int
	Revision uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Links        int64
	Keys         int64
	Sessions     int64
	Frames       int64
	Seals        int64
	Retires      int64
	Closed       int64
	Rejected     int64
	Restores     int64
	Scanned      int
	LinksHeld    int
	KeysHeld     int
	SessionsHeld int
	WindowsHeld  int
	Revision     uint64
}

// keyRow keeps one key generation of one link.
type keyRow struct {
	keyGen   uint64
	bytes    int32
	sealed   bool
	sessions map[string]struct{}
}

// sessionRow keeps one established session.
type sessionRow struct {
	session string
	link    string
	keyGen  uint64
}

// linkRow keeps one IDE link, its key generations and its session index.
type linkRow struct {
	link     string
	keyGen   uint64
	keys     map[uint64]*keyRow
	sessions map[string]*sessionRow
}

// windowRow keeps the replay window of one session. It is a separate index so
// that frame acceptance never walks the session table.
type windowRow struct {
	session  string
	highest  uint64
	received map[uint64]struct{}
}

// sealRow is one open key-generation seal.
type sealRow struct {
	ticket   string
	link     string
	keyGen   uint64
	sessions int
	open     bool
}

// IDELinkLedger arbitrates the link keyring and the session ledger. The
// keyring side keeps, per link, the current key generation and the installed
// generations with their reverse session index; the session side keeps the
// established sessions and their replay windows. Both sides share one link cap,
// one session cap, one key-history cap, one replay-window width, one ledger
// revision and one set of counters.
type IDELinkLedger struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	links      map[string]*linkRow
	windows    map[string]*windowRow
	tickets    map[string]*sealRow
	pending    map[string]string
	nextTicket uint64
	lastFrame  DecryptReceipt
	lastSeal   SealReport
	lastRetire RetireReport
	stats      Stats
}

// NewIDELinkLedger builds an empty ledger with the given bounds.
func NewIDELinkLedger(cfg Config) *IDELinkLedger {
	return &IDELinkLedger{
		cfg:     cfg,
		links:   make(map[string]*linkRow),
		windows: make(map[string]*windowRow),
		tickets: make(map[string]*sealRow),
		pending: make(map[string]string),
	}
}

// Config returns the bounds the ledger was built with.
func (l *IDELinkLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the links, sessions or key generations the
// ledger already holds. A rejected configuration leaves the previous bounds
// untouched.
func (l *IDELinkLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (l *IDELinkLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// LinkCount reports how many ide links are registered.
func (l *IDELinkLedger) LinkCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.links)
}

// Links lists the registered links in ascending identifier order.
func (l *IDELinkLedger) Links() []LinkView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.links))
	for id := range l.links {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]LinkView, 0, len(ids))
	for _, id := range ids {
		views = append(views, linkView(l.links[id]))
	}
	return views
}

// Link reports one registered link. KeyGen is the current key generation and
// also the policy floor that frames and snapshots are held to.
func (l *IDELinkLedger) Link(link string) (LinkView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.links[link]
	if !ok {
		return LinkView{}, false
	}
	return linkView(row), true
}

// KeyCount reports how many key generations one link holds.
func (l *IDELinkLedger) KeyCount(link string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.links[link]
	if !ok {
		return 0
	}
	return len(row.keys)
}

// Keys lists the key generations of one link in ascending generation order.
func (l *IDELinkLedger) Keys(link string) []KeyView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.links[link]
	if !ok {
		return nil
	}
	gens := make([]uint64, 0, len(row.keys))
	for gen := range row.keys {
		gens = append(gens, gen)
	}
	sort.Slice(gens, func(i, j int) bool { return gens[i] < gens[j] })
	views := make([]KeyView, 0, len(gens))
	for _, gen := range gens {
		views = append(views, keyView(row.link, row.keys[gen]))
	}
	return views
}

// Key reports one key generation of one link.
func (l *IDELinkLedger) Key(link string, keyGen uint64) (KeyView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.links[link]
	if !ok {
		return KeyView{}, false
	}
	key, ok := row.keys[keyGen]
	if !ok {
		return KeyView{}, false
	}
	return keyView(row.link, key), true
}

// KeySessions lists, in ascending identifier order, the sessions bound to one
// key generation.
func (l *IDELinkLedger) KeySessions(link string, keyGen uint64) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.links[link]
	if !ok {
		return nil
	}
	key, ok := row.keys[keyGen]
	if !ok {
		return nil
	}
	return sortedKeys(key.sessions)
}

// SessionCount reports how many sessions one link carries.
func (l *IDELinkLedger) SessionCount(link string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.links[link]
	if !ok {
		return 0
	}
	return len(row.sessions)
}

// Sessions lists the sessions of one link in ascending identifier order.
func (l *IDELinkLedger) Sessions(link string) []SessionView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.links[link]
	if !ok {
		return nil
	}
	views := make([]SessionView, 0, len(row.sessions))
	for _, id := range sortedSessionIDs(row.sessions) {
		views = append(views, l.sessionView(id))
	}
	return views
}

// Session reports one established session.
func (l *IDELinkLedger) Session(session string) (SessionView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.links[linkOf(l.links, session)]
	if !ok {
		return SessionView{}, false
	}
	if _, ok := row.sessions[session]; !ok {
		return SessionView{}, false
	}
	return l.sessionView(session), true
}

// Window reports the replay window of one session.
func (l *IDELinkLedger) Window(session string) (WindowView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	window, ok := l.windows[session]
	if !ok {
		return WindowView{}, false
	}
	return l.windowView(window), true
}

// AddLink registers one ide link. The identifier must be non-empty, must be
// unique and the link table must still have room. A new link starts with no key
// generation, no sessions and no seal.
func (l *IDELinkLedger) AddLink(link string) (LinkView, error) {
	return LinkView{}, errNotImplemented
}

// InstallKey installs the first key generation of one link. The link must exist,
// the key material must be positive, no key generation may be installed yet and
// the key history must still have room. The installed generation is the policy
// floor of the link.
func (l *IDELinkLedger) InstallKey(link string, keyBytes int32) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// UpdateIDEKey rotates one link to its next key generation. The link must hold
// an installed generation, the key material must be positive, the next
// generation must still fit in the key history and the new generation becomes
// the policy floor: sessions and restored payloads below it are stale.
func (l *IDELinkLedger) UpdateIDEKey(link string, keyBytes int32) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// RetireKey removes one older key generation. The expected generation must equal
// the current generation of the link; the retired generation must exist and must
// not be the current one. Every session bound to the retired generation is
// closed with it and its replay window is released.
func (l *IDELinkLedger) RetireKey(link string, keyGen uint64, expected uint64) (RetireReport, error) {
	return RetireReport{}, errNotImplemented
}

// EstablishIDESession opens one session on the current key generation. The
// identifier must be non-empty and must not name an active session; the link
// must hold a key generation, the requested generation must equal it and must
// not be sealed; the session cap must still have room. A fresh session starts
// with an empty replay window.
func (l *IDELinkLedger) EstablishIDESession(link string, session string, keyGen uint64) (SessionView, error) {
	return SessionView{}, errNotImplemented
}

// DecryptFrame accepts one frame sequence number on one session. The session must
// be active, the sequence number must be positive, the session's key generation
// must not be below the link policy floor, and the sequence must be new inside
// the replay window of the session.
func (l *IDELinkLedger) DecryptFrame(session string, seq uint64) (DecryptReceipt, error) {
	return DecryptReceipt{}, errNotImplemented
}

// CloseSession closes one active session. The expected generation must equal the
// generation the session was established on. Closing releases the session from
// its link and its key generation and drops its replay window.
func (l *IDELinkLedger) CloseSession(session string, expected uint64) (CloseReport, error) {
	return CloseReport{}, errNotImplemented
}

// BeginSeal opens one seal ceremony on the current key generation. The expected
// generation must equal the link's current generation, no seal may already be
// pending for the link, and the ticket records the generation and the session
// count at open time.
func (l *IDELinkLedger) BeginSeal(link string, expected uint64) (SealTicket, error) {
	return SealTicket{}, errNotImplemented
}

// CommitSeal completes one seal ceremony. The ticket must still be open and the
// link's current generation must still equal the generation recorded at open
// time; an accepted commit freezes the generation against new sessions. The
// report's Sealed is the number of sealed generations of the link.
func (l *IDELinkLedger) CommitSeal(ticket string) (SealReport, error) {
	return SealReport{}, errNotImplemented
}

// AbortSeal closes one open seal ticket without freezing the generation.
func (l *IDELinkLedger) AbortSeal(ticket string) error {
	return errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *IDELinkLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, revision,
// links, key generations, sessions, replay windows and counters are restored
// together. The current key generation of every link the target already knows is
// the policy floor and is never lowered: a payload that carries an older
// generation for such a link is rejected as a whole. A malformed payload is
// rejected without changing the current ledger.
func (l *IDELinkLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *IDELinkLedger) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (l *IDELinkLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{Links: len(l.links), Windows: len(l.windows), Revision: l.revision}
	for _, row := range l.links {
		summary.Keys += len(row.keys)
		summary.Sessions += len(row.sessions)
		for _, key := range row.keys {
			if key.sealed {
				summary.Sealed++
			}
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *IDELinkLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.LinksHeld = len(l.links)
	stats.KeysHeld = 0
	stats.SessionsHeld = 0
	for _, row := range l.links {
		stats.KeysHeld += len(row.keys)
		stats.SessionsHeld += len(row.sessions)
	}
	stats.WindowsHeld = len(l.windows)
	stats.Revision = l.revision
	return stats
}

// LastDecrypt reports the most recent accepted frame.
func (l *IDELinkLedger) LastDecrypt() DecryptReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastFrame
}

// LastSeal reports the most recent committed seal.
func (l *IDELinkLedger) LastSeal() SealReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastSeal
}

// LastRetire reports the most recent retired key generation.
func (l *IDELinkLedger) LastRetire() RetireReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastRetire
}

func linkView(row *linkRow) LinkView {
	view := LinkView{Link: row.link, KeyGen: row.keyGen, Keys: len(row.keys), Sessions: len(row.sessions)}
	for _, key := range row.keys {
		if key.sealed {
			view.Sealed++
		}
	}
	return view
}

func keyView(link string, row *keyRow) KeyView {
	return KeyView{
		Link:     link,
		KeyGen:   row.keyGen,
		Bytes:    row.bytes,
		Sealed:   row.sealed,
		Sessions: len(row.sessions),
	}
}

func (l *IDELinkLedger) sessionView(session string) SessionView {
	link, ok := l.links[linkOf(l.links, session)]
	if !ok {
		return SessionView{}
	}
	row, ok := link.sessions[session]
	if !ok {
		return SessionView{}
	}
	view := SessionView{Session: session, Link: row.link, KeyGen: row.keyGen, Active: true}
	if window, ok := l.windows[session]; ok {
		view.Highest = window.highest
		view.Received = len(window.received)
	}
	return view
}

func (l *IDELinkLedger) windowView(row *windowRow) WindowView {
	return WindowView{
		Session:  row.session,
		Highest:  row.highest,
		Floor:    windowFloor(row.highest, l.cfg.ReplayWindow),
		Received: len(row.received),
	}
}

func windowFloor(highest uint64, width int) uint64 {
	if width < 1 {
		width = 1
	}
	if highest < uint64(width) {
		return 1
	}
	return highest - uint64(width) + 1
}

func sortedKeys(set map[string]struct{}) []string {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedSessionIDs(set map[string]*sessionRow) []string {
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func linkOf(links map[string]*linkRow, session string) string {
	for id, row := range links {
		if _, ok := row.sessions[session]; ok {
			return id
		}
	}
	return ""
}

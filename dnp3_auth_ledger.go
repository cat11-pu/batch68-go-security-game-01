package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the DNP3 secure-authentication ledger.
var (
	ErrConfig             = errors.New("invalid dnp3 config")
	ErrArgument           = errors.New("invalid dnp3 argument")
	ErrUnknownDevice      = errors.New("unknown dnp3 device")
	ErrDuplicateDevice    = errors.New("dnp3 device already registered")
	ErrDeviceLimit        = errors.New("dnp3 device table full")
	ErrKeyOrder           = errors.New("key generation must advance one step")
	ErrKeyHistory         = errors.New("dnp3 key history full")
	ErrKeyStale           = errors.New("key generation is not the current one")
	ErrUnknownChallenge   = errors.New("unknown dnp3 challenge")
	ErrDuplicateChallenge = errors.New("dnp3 challenge already issued")
	ErrChallengeLimit     = errors.New("challenge table full")
	ErrChallengePending   = errors.New("device already has an open challenge")
	ErrChallengeUsed      = errors.New("challenge already answered")
	ErrChallengeExpired   = errors.New("challenge expired")
	ErrReplay             = errors.New("counter already received")
	ErrReplayWindow       = errors.New("counter outside the replay window")
	ErrUnknownTicket      = errors.New("unknown authentication ticket")
	ErrTicketClosed       = errors.New("authentication ticket already closed")
	ErrSnapshot           = errors.New("malformed dnp3 snapshot")
	ErrInvariant          = errors.New("dnp3 ledger invariant violated")
)

// Config bounds one DNP3 secure-authentication ledger. Every bound must be
// positive.
type Config struct {
	MaxDevices             int // devices that may be registered at once
	MaxChallengesPerDevice int // challenges one device may hold at once
	MaxReplayWindow        int // counters remembered per key generation
	MaxKeyHistory          int // key generations one device may hold at once
	MaxScan                int // entries one operation may inspect
}

// DeviceView reports one registered device.
type DeviceView struct {
	Device     string
	KeyGen     uint64
	Keys       int
	Challenges int
	Open       int
	Highest    uint64
	Received   int
	Aggregated bool
}

// KeyView reports one installed key generation.
type KeyView struct {
	Device string
	KeyGen uint64
}

// ChallengeView reports one challenge.
type ChallengeView struct {
	Challenge string
	Device    string
	KeyGen    uint64
	Used      bool
}

// WindowView reports the replay window of one key generation.
type WindowView struct {
	Device   string
	KeyGen   uint64
	Highest  uint64
	Floor    uint64
	Received int
}

// AuthTicket is one open two-stage authentication.
type AuthTicket struct {
	Ticket    string
	Device    string
	Challenge string
	KeyGen    uint64
	Counter   uint64
}

// AuthReceipt is the outcome of one accepted authentication.
type AuthReceipt struct {
	Device    string
	Challenge string
	KeyGen    uint64
	Counter   uint64
	Highest   uint64
	Received  int
	Scanned   int
	Revision  uint64
}

// ExpireReport describes one expire pass.
type ExpireReport struct {
	Device   string
	Dropped  int
	Open     int
	Scanned  int
	Revision uint64
}

// Summary reports the shape of the ledger.
type Summary struct {
	Devices    int
	Keys       int
	Challenges int
	Open       int
	Received   int
	Revision   uint64
}

// Stats counts the activity of one ledger.
type Stats struct {
	Devices        int64
	Keys           int64
	Challenges     int64
	Auths          int64
	Aborts         int64
	Expires        int64
	Rejected       int64
	Restores       int64
	Scanned        int
	DevicesHeld    int
	KeysHeld       int
	ChallengesHeld int
	Revision       uint64
}

// keyRow keeps one installed key generation.
type keyRow struct {
	keyGen uint64
}

// challengeRow keeps one issued challenge.
type challengeRow struct {
	challenge string
	device    string
	keyGen    uint64
	used      bool
	order     uint64
}

// windowRow keeps the received counters of one key generation.
type windowRow struct {
	device   string
	keyGen   uint64
	highest  uint64
	received map[uint64]struct{}
}

// deviceRow keeps one outstation, its key history, its challenges and its
// replay windows.
type deviceRow struct {
	device     string
	keyGen     uint64
	keys       map[uint64]*keyRow
	challenges map[string]*challengeRow
	windows    map[uint64]*windowRow
	aggregated bool
}

// authRow is one open two-stage authentication.
type authRow struct {
	ticket    string
	device    string
	challenge string
	keyGen    uint64
	counter   uint64
	open      bool
}

// DNP3AuthLedger arbitrates the device keyring and the challenge table. The
// keyring side keeps, per device, the current key generation, the installed
// generations and the replay window of each generation; the challenge side
// keeps the issued challenges, their generation, their answered flag and the
// open two-stage tickets. Both sides share one device cap, one challenge cap,
// one replay-window width, one key-history cap, one ledger revision and one set
// of counters.
type DNP3AuthLedger struct {
	cfg Config

	mu         sync.Mutex
	revision   uint64
	devices    map[string]*deviceRow
	challenges map[string]*challengeRow
	tickets    map[string]*authRow
	nextTicket uint64
	nextOrder  uint64
	lastAuth   AuthReceipt
	lastExpire ExpireReport
	stats      Stats
}

// NewDNP3AuthLedger builds an empty ledger with the given bounds.
func NewDNP3AuthLedger(cfg Config) *DNP3AuthLedger {
	return &DNP3AuthLedger{
		cfg:        cfg,
		devices:    make(map[string]*deviceRow),
		challenges: make(map[string]*challengeRow),
		tickets:    make(map[string]*authRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *DNP3AuthLedger) Config() Config {
	return l.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the devices, challenges or key generations
// the ledger already holds. A rejected configuration leaves the previous bounds
// untouched.
func (l *DNP3AuthLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole ledger.
func (l *DNP3AuthLedger) Generation() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

// DeviceCount reports how many devices are registered.
func (l *DNP3AuthLedger) DeviceCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.devices)
}

// Devices lists the registered devices in ascending identifier order.
func (l *DNP3AuthLedger) Devices() []DeviceView {
	l.mu.Lock()
	defer l.mu.Unlock()
	ids := make([]string, 0, len(l.devices))
	for id := range l.devices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]DeviceView, 0, len(ids))
	for _, id := range ids {
		views = append(views, l.deviceView(l.devices[id]))
	}
	return views
}

// Device reports one registered device.
func (l *DNP3AuthLedger) Device(device string) (DeviceView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.devices[device]
	if !ok {
		return DeviceView{}, false
	}
	return l.deviceView(row), true
}

// KeyCount reports how many key generations one device holds.
func (l *DNP3AuthLedger) KeyCount(device string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.devices[device]
	if !ok {
		return 0
	}
	return len(row.keys)
}

// Keys lists the key generations of one device in ascending generation order.
func (l *DNP3AuthLedger) Keys(device string) []KeyView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.devices[device]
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
		views = append(views, KeyView{Device: row.device, KeyGen: gen})
	}
	return views
}

// Key reports one installed key generation of one device.
func (l *DNP3AuthLedger) Key(device string, keyGen uint64) (KeyView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.devices[device]
	if !ok {
		return KeyView{}, false
	}
	if _, ok := row.keys[keyGen]; !ok {
		return KeyView{}, false
	}
	return KeyView{Device: row.device, KeyGen: keyGen}, true
}

// ChallengeCount reports how many challenge records one device holds.
func (l *DNP3AuthLedger) ChallengeCount(device string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.devices[device]
	if !ok {
		return 0
	}
	return len(row.challenges)
}

// Challenges lists the challenge records of one device in ascending identifier
// order.
func (l *DNP3AuthLedger) Challenges(device string) []ChallengeView {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.devices[device]
	if !ok {
		return nil
	}
	ids := make([]string, 0, len(row.challenges))
	for id := range row.challenges {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]ChallengeView, 0, len(ids))
	for _, id := range ids {
		views = append(views, challengeView(row.challenges[id]))
	}
	return views
}

// Challenge reports one challenge by identifier.
func (l *DNP3AuthLedger) Challenge(challenge string) (ChallengeView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.challenges[challenge]
	if !ok {
		return ChallengeView{}, false
	}
	return challengeView(row), true
}

// Window reports the replay window of one key generation of one device.
func (l *DNP3AuthLedger) Window(device string, keyGen uint64) (WindowView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.devices[device]
	if !ok {
		return WindowView{}, false
	}
	window, ok := row.windows[keyGen]
	if !ok {
		return WindowView{}, false
	}
	return l.windowView(window), true
}

// AddDevice registers one device and installs its first key generation. The
// identifier must be non-empty, must be unique and the device table must still
// have room. A new device starts in direct mode on generation one with no
// challenges and no received counters.
func (l *DNP3AuthLedger) AddDevice(device string) (DeviceView, error) {
	return DeviceView{}, errNotImplemented
}

// UpdateKey installs the next key generation of one device. The requested
// generation must be exactly one step above the current one and the key history
// must still have room. An accepted update moves the device to the new
// generation, which is the only generation later challenges may use.
func (l *DNP3AuthLedger) UpdateKey(device string, keyGen uint64) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// SetAggregation switches one device between direct and aggregated challenge
// mode. Aggregated mode allows several open challenges; switching back to
// direct mode keeps the oldest open challenge and expires every other open
// challenge of that device.
func (l *DNP3AuthLedger) SetAggregation(device string, aggregated bool) (DeviceView, error) {
	return DeviceView{}, errNotImplemented
}

// IssueChallenge issues one challenge to one device. The identifier must be
// non-empty and must not repeat a live record, the device must be registered,
// the requested generation must equal the device's current generation, and the
// challenge table must still have room. Direct mode allows one open challenge
// per device; aggregated mode allows several.
func (l *DNP3AuthLedger) IssueChallenge(device string, challenge string, keyGen uint64) (ChallengeView, error) {
	return ChallengeView{}, errNotImplemented
}

// Authenticate answers one challenge in a single step. The challenge must be
// live and unanswered, the requested generation must equal the device's current
// generation and the counter must be new inside that generation's replay window.
// An accepted answer marks the challenge answered, records the counter and
// advances the revision.
func (l *DNP3AuthLedger) Authenticate(device string, challenge string, counter uint64, keyGen uint64) (AuthReceipt, error) {
	return AuthReceipt{}, errNotImplemented
}

// BeginAuth opens one two-stage authentication. The challenge must be live and
// unanswered and the request is registered with the generation and the counter
// the caller observed; nothing is marked answered yet.
func (l *DNP3AuthLedger) BeginAuth(device string, challenge string, counter uint64, keyGen uint64) (AuthTicket, error) {
	return AuthTicket{}, errNotImplemented
}

// CommitAuth completes one two-stage authentication. The ticket must still be
// open; the device's current generation must still equal the generation recorded
// at begin time and the counter must still be acceptable in that generation's
// replay window. An accepted commit marks the challenge answered and records the
// counter.
func (l *DNP3AuthLedger) CommitAuth(ticket string) (AuthReceipt, error) {
	return AuthReceipt{}, errNotImplemented
}

// AbortAuth closes one open authentication ticket without marking the challenge
// answered.
func (l *DNP3AuthLedger) AbortAuth(ticket string) error {
	return errNotImplemented
}

// Expire drops the answered challenges of one device. A pass that drops nothing
// returns a zero report and leaves the revision untouched.
func (l *DNP3AuthLedger) Expire(device string) (ExpireReport, error) {
	return ExpireReport{}, errNotImplemented
}

// Snapshot exports the whole ledger as opaque bytes.
func (l *DNP3AuthLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole ledger with one exported earlier. Bounds, revision,
// devices, key generations, challenges, replay windows, open tickets and
// counters are restored together; a malformed payload is rejected without
// changing the current ledger.
func (l *DNP3AuthLedger) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the ledger.
func (l *DNP3AuthLedger) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the ledger.
func (l *DNP3AuthLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := Summary{Devices: len(l.devices), Revision: l.revision}
	for _, row := range l.devices {
		summary.Keys += len(row.keys)
		summary.Challenges += len(row.challenges)
		for _, challenge := range row.challenges {
			if !challenge.used {
				summary.Open++
			}
		}
		for _, window := range row.windows {
			summary.Received += len(window.received)
		}
	}
	return summary
}

// Stats reports the counters of the ledger.
func (l *DNP3AuthLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	stats := l.stats
	stats.DevicesHeld = len(l.devices)
	stats.KeysHeld = 0
	stats.ChallengesHeld = 0
	for _, row := range l.devices {
		stats.KeysHeld += len(row.keys)
		stats.ChallengesHeld += len(row.challenges)
	}
	stats.Revision = l.revision
	return stats
}

// LastAuth reports the most recent accepted authentication.
func (l *DNP3AuthLedger) LastAuth() AuthReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastAuth
}

// LastExpire reports the most recent expire pass.
func (l *DNP3AuthLedger) LastExpire() ExpireReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastExpire
}

func (l *DNP3AuthLedger) deviceView(row *deviceRow) DeviceView {
	view := DeviceView{Device: row.device, KeyGen: row.keyGen, Keys: len(row.keys), Aggregated: row.aggregated}
	for _, challenge := range row.challenges {
		view.Challenges++
		if !challenge.used {
			view.Open++
		}
	}
	if window, ok := row.windows[row.keyGen]; ok {
		view.Highest = window.highest
		view.Received = len(window.received)
	}
	return view
}

func challengeView(row *challengeRow) ChallengeView {
	return ChallengeView{
		Challenge: row.challenge,
		Device:    row.device,
		KeyGen:    row.keyGen,
		Used:      row.used,
	}
}

func (l *DNP3AuthLedger) windowView(row *windowRow) WindowView {
	return WindowView{
		Device:   row.device,
		KeyGen:   row.keyGen,
		Highest:  row.highest,
		Floor:    windowFloor(row.highest, l.cfg.MaxReplayWindow),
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

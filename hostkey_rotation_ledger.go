package task

import (
	"errors"
	"fmt"
	"sync"
)

// Errors reported by the host key rotation ledger.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrHostExists         = errors.New("host already enrolled")
	ErrHostUnknown        = errors.New("host not enrolled")
	ErrHostRetired        = errors.New("host retired")
	ErrHostCap            = errors.New("host capacity exhausted")
	ErrKeyExists          = errors.New("host key already offered")
	ErrKeyUnknown         = errors.New("host key not found")
	ErrKeyRevoked         = errors.New("host key revoked")
	ErrKeyRetired         = errors.New("host key retired")
	ErrKeyCap             = errors.New("host key capacity exhausted")
	ErrWindowExists       = errors.New("a rotation window is already open for this host")
	ErrWindowUnknown      = errors.New("rotation window not found")
	ErrWindowSealed       = errors.New("rotation window already sealed")
	ErrWindowClosed       = errors.New("rotation window already closed")
	ErrWindowCap          = errors.New("rotation window capacity exhausted")
	ErrOverlapInvalid     = errors.New("rotation overlap is out of bounds")
	ErrGenerationMismatch = errors.New("generation does not match the key")
	ErrPinMismatch        = errors.New("offered fingerprint does not match the client pin")
	ErrBadLedger          = errors.New("malformed ledger state")
)

// Host, key and rotation window states kept by the ledger.
const (
	HostEnrolled = "enrolled"
	HostRetired  = "retired"
	KeyOffered   = "offered"
	KeyStaged    = "staged"
	KeyPrimary   = "primary"
	KeyRetired   = "retired"
	KeyRevoked   = "revoked"
	WindowOpen   = "open"
	WindowSealed = "sealed"
	WindowClosed = "closed"
)

// RotationLimits bounds one host key rotation ledger. MaxKeysPerHost is the
// number of keys one host may keep across generations, MaxOpenWindows the
// number of simultaneous overlap windows, MaxOverlap the longest allowed
// overlap, and MaxComparePerVerify the keys one offer verification may inspect.
type RotationLimits struct {
	MaxHosts            int
	MaxKeysPerHost      int
	MaxOpenWindows      int
	MaxOverlap          int
	MaxComparePerVerify int
}

// HostView is the externally visible state of one enrolled host.
type HostView struct {
	Host       string
	Generation int
	Primary    string
	Staged     int
	State      string
}

// KeyView is the externally visible state of one host key.
type KeyView struct {
	Host        string
	Fingerprint string
	Generation  int
	State       string
}

// WindowView is the externally visible state of one rotation overlap window.
type WindowView struct {
	WindowID       string
	Host           string
	Candidate      string
	FromGeneration int
	ToGeneration   int
	State          string
	Remaining      int
}

// Verification is the outcome of one client offer check.
type Verification struct {
	Host        string
	Fingerprint string
	Generation  int
	Trusted     bool
	Comparisons int
}

// ClientPin is one client side host key pin.
type ClientPin struct {
	Client      string
	Host        string
	Fingerprint string
	Generation  int
}

// hostEntry is one enrolled host, its keys and its open window.
type hostEntry struct {
	view   HostView
	keys   map[string]*KeyView
	order  []string
	window string
}

// HostKeyRotationLedger stages a candidate host key, opens an overlap window,
// seals it into a new generation and checks client offers against the current
// primary or the staged candidate.
type HostKeyRotationLedger struct {
	limits      RotationLimits
	mu          sync.Mutex
	seq         uint64
	hosts       map[string]*hostEntry
	windows     map[string]*WindowView
	pins        map[string]map[string]*ClientPin
	order       []string
	windowOrder []string
	openWindows int
}

// NewHostKeyRotationLedger builds an empty ledger with the given bounds.
func NewHostKeyRotationLedger(limits RotationLimits) *HostKeyRotationLedger {
	return &HostKeyRotationLedger{
		limits:  limits,
		hosts:   make(map[string]*hostEntry),
		windows: make(map[string]*WindowView),
		pins:    make(map[string]map[string]*ClientPin),
	}
}

// ApplyLimits replaces the bounds of the ledger. Every bound must be positive;
// a rejected update leaves the previous bounds in place.
func (l *HostKeyRotationLedger) ApplyLimits(limits RotationLimits) error {
	if !validRotationLimits(limits) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = limits
	return nil
}

// Limits returns the bounds the ledger was built with.
func (l *HostKeyRotationLedger) Limits() RotationLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// EnrollHost starts tracking one SSH host at generation one.
func (l *HostKeyRotationLedger) EnrollHost(host string) (HostView, error) {
	if host == "" {
		return HostView{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.hosts[host]; exists {
		return HostView{}, ErrHostExists
	}
	if len(l.hosts) >= l.limits.MaxHosts {
		return HostView{}, ErrHostCap
	}
	entry := &hostEntry{
		keys: make(map[string]*KeyView),
		view: HostView{
			Host:       host,
			Generation: 1,
			State:      HostEnrolled,
		},
	}
	l.hosts[host] = entry
	l.order = append(l.order, host)
	return entry.view, nil
}

// HostOf returns the public view of one enrolled host.
func (l *HostKeyRotationLedger) HostOf(host string) (HostView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return HostView{}, false
	}
	return entry.view, true
}

// Hosts lists every enrolled host in enrollment order.
func (l *HostKeyRotationLedger) Hosts() []HostView {
	l.mu.Lock()
	defer l.mu.Unlock()
	views := make([]HostView, 0, len(l.order))
	for _, host := range l.order {
		views = append(views, l.hosts[host].view)
	}
	return views
}

// RetireHost retires one host and removes it from offer verification.
func (l *HostKeyRotationLedger) RetireHost(host string) (HostView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return HostView{}, ErrHostUnknown
	}
	if entry.view.State == HostRetired {
		return HostView{}, ErrHostRetired
	}
	entry.view.State = HostRetired
	return entry.view, nil
}

// OfferKey records one candidate host key under the host's current generation.
// The first key offered to a host becomes its primary key.
func (l *HostKeyRotationLedger) OfferKey(host, fingerprint string) (KeyView, error) {
	if host == "" || fingerprint == "" {
		return KeyView{}, ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return KeyView{}, ErrHostUnknown
	}
	if entry.view.State == HostRetired {
		return KeyView{}, ErrHostRetired
	}
	if _, exists := entry.keys[fingerprint]; exists {
		return KeyView{}, ErrKeyExists
	}
	if len(entry.order) >= l.limits.MaxKeysPerHost {
		return KeyView{}, ErrKeyCap
	}
	state := KeyOffered
	if entry.view.Primary == "" {
		state = KeyPrimary
	}
	key := &KeyView{
		Host:        host,
		Fingerprint: fingerprint,
		Generation:  entry.view.Generation,
		State:       state,
	}
	entry.order = append(entry.order, fingerprint)
	entry.keys[fingerprint] = key
	if state == KeyPrimary {
		entry.view.Primary = fingerprint
	}
	return *key, nil
}

// KeyOf returns the public view of one host key.
func (l *HostKeyRotationLedger) KeyOf(host, fingerprint string) (KeyView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return KeyView{}, false
	}
	key, ok := entry.keys[fingerprint]
	if !ok {
		return KeyView{}, false
	}
	return *key, true
}

// KeysOf lists the keys of one host in offer order.
func (l *HostKeyRotationLedger) KeysOf(host string) []KeyView {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.hosts[host]
	if !ok {
		return nil
	}
	keys := make([]KeyView, 0, len(entry.order))
	for _, fingerprint := range entry.order {
		keys = append(keys, *entry.keys[fingerprint])
	}
	return keys
}

// HostCount reports how many hosts are enrolled.
func (l *HostKeyRotationLedger) HostCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.hosts)
}

// validRotationLimits reports whether the bounds are usable.
func validRotationLimits(limits RotationLimits) bool {
	return limits.MaxHosts > 0 &&
		limits.MaxKeysPerHost > 0 &&
		limits.MaxOpenWindows > 0 &&
		limits.MaxOverlap > 0 &&
		limits.MaxComparePerVerify > 0
}

// nextWindowID mints a process-unique identifier for one rotation window.
func (l *HostKeyRotationLedger) nextWindowID() string {
	l.seq++
	return fmt.Sprintf("window-%d", l.seq)
}

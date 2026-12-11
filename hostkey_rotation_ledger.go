package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
	limits  RotationLimits
	mu      sync.Mutex
	seq     uint64
	hosts   map[string]*hostEntry
	windows map[string]*WindowView
	pins    map[string]*ClientPin
	order   []string
}

// NewHostKeyRotationLedger builds an empty ledger with the given bounds.
func NewHostKeyRotationLedger(limits RotationLimits) *HostKeyRotationLedger {
	return &HostKeyRotationLedger{
		limits:  limits,
		hosts:   make(map[string]*hostEntry),
		windows: make(map[string]*WindowView),
		pins:    make(map[string]*ClientPin),
	}
}

// ApplyLimits replaces the bounds of the ledger. Every bound must be positive;
// a rejected update leaves the previous bounds in place.
func (l *HostKeyRotationLedger) ApplyLimits(limits RotationLimits) error {
	return errNotImplemented
}

// Limits returns the bounds the ledger was built with.
func (l *HostKeyRotationLedger) Limits() RotationLimits {
	return l.limits
}

// EnrollHost starts tracking one SSH host at generation one.
func (l *HostKeyRotationLedger) EnrollHost(host string) (HostView, error) {
	return HostView{}, errNotImplemented
}

// HostOf returns the public view of one enrolled host.
func (l *HostKeyRotationLedger) HostOf(host string) (HostView, bool) {
	return HostView{}, false
}

// Hosts lists every enrolled host in enrollment order.
func (l *HostKeyRotationLedger) Hosts() []HostView {
	return nil
}

// RetireHost retires one host and removes it from offer verification.
func (l *HostKeyRotationLedger) RetireHost(host string) (HostView, error) {
	return HostView{}, errNotImplemented
}

// OfferKey records one candidate host key under the host's current generation.
// The first key offered to a host becomes its primary key.
func (l *HostKeyRotationLedger) OfferKey(host, fingerprint string) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// KeyOf returns the public view of one host key.
func (l *HostKeyRotationLedger) KeyOf(host, fingerprint string) (KeyView, bool) {
	return KeyView{}, false
}

// KeysOf lists the keys of one host in offer order.
func (l *HostKeyRotationLedger) KeysOf(host string) []KeyView {
	return nil
}

// HostCount reports how many hosts are enrolled.
func (l *HostKeyRotationLedger) HostCount() int {
	return 0
}

// validRotationLimits reports whether the bounds are usable.
func validRotationLimits(limits RotationLimits) bool {
	return limits.MaxHosts > 0 &&
		limits.MaxKeysPerHost > 0 &&
		limits.MaxOpenWindows > 0 &&
		limits.MaxOverlap > 0 &&
		limits.MaxComparePerVerify > 0
}

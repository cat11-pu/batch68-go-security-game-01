package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// Errors reported by the device pairing ledger.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrDeviceUnknown      = errors.New("device not enrolled")
	ErrDeviceExists       = errors.New("device already enrolled")
	ErrDeviceRetired      = errors.New("device retired")
	ErrDeviceBusy         = errors.New("device still holds sessions or credentials")
	ErrDeviceMismatch     = errors.New("session belongs to another device")
	ErrDeviceCap          = errors.New("device capacity exhausted")
	ErrSessionUnknown     = errors.New("pairing session not found")
	ErrSessionExpired     = errors.New("pairing session expired")
	ErrSessionState       = errors.New("pairing session is not in the required state")
	ErrSessionDenied      = errors.New("pairing session denied")
	ErrSessionCap         = errors.New("pairing session capacity exhausted")
	ErrUserCodeUnknown    = errors.New("user code not found")
	ErrChallengeMismatch  = errors.New("challenge response does not match")
	ErrChallengePending   = errors.New("pairing challenge has not been answered")
	ErrChallengeExhausted = errors.New("pairing challenge attempts exhausted")
	ErrCredentialUnknown  = errors.New("device credential not found")
	ErrCredentialCap      = errors.New("device credential capacity exhausted")
	ErrCredentialRevoked  = errors.New("device credential revoked")
	ErrAlreadyCollected   = errors.New("pairing session already converted to a credential")
	ErrPollTooSoon        = errors.New("collection attempted before the poll interval")
	ErrScopeInvalid       = errors.New("invalid scope")
	ErrScopeExceeds       = errors.New("requested scope exceeds the pairing scope")
	ErrBadLedger          = errors.New("malformed pairing ledger")
)

// Device, pairing session and credential states kept by the ledger.
const (
	DeviceActive      = "active"
	DeviceRetired     = "retired"
	SessionOffered    = "offered"
	SessionClaimed    = "claimed"
	SessionChallenged = "challenged"
	SessionConfirmed  = "confirmed"
	SessionConverted  = "converted"
	SessionExpired    = "expired"
	SessionDenied     = "denied"
	CredentialMinted  = "minted"
	CredentialRotated = "rotated"
	CredentialRevoked = "revoked"
)

// PairingLimits bounds one device pairing ledger. MaxScopeSegments is the
// largest scope a pairing may request, ChallengeAttempts the number of wrong
// challenge responses a session tolerates, and PollIntervalTicks the wait
// between confirmation and credential collection.
type PairingLimits struct {
	MaxDevices              int
	MaxSessionsPerDevice    int
	MaxCredentials          int
	MaxCredentialsPerDevice int
	MaxScopeSegments        int
	ChallengeAttempts       int
	PairingTTLTicks         int
	PollIntervalTicks       int
}

// DeviceView is the externally visible state of one device. Sessions counts
// the pairing sessions that are still live and Credentials the credentials
// that are not revoked.
type DeviceView struct {
	Device      string
	State       string
	Sessions    int
	Credentials int
}

// PairingSession is one device pairing ceremony. Nonce is the challenge the
// user must echo back after the session is claimed by a subject.
type PairingSession struct {
	ID        string
	UserCode  string
	Device    string
	Scope     string
	State     string
	Claimer   string
	Nonce     string
	Attempts  int
	ExpiresAt int
}

// UserCodeView is what a user sees for one human-readable pairing code.
type UserCodeView struct {
	Code   string
	Device string
	Scope  string
	State  string
}

// DeviceCredential is one credential minted from a converted pairing session.
type DeviceCredential struct {
	ID      string
	Device  string
	Subject string
	Scope   string
	Gen     uint64
	State   string
}

// PairingStats counts the activity of one ledger.
type PairingStats struct {
	Devices           int
	Sessions          int
	Offered           int
	Claimed           int
	Challenged        int
	Confirmed         int
	Converted         int
	Credentials       int
	Rotations         int
	Revoked           int
	Expired           int
	ChallengeFailures int
	Rejects           int
}

// deviceEntry is one device and the sessions and credentials it owns.
type deviceEntry struct {
	view            DeviceView
	sessions        map[string]bool
	credentials     map[string]bool
	credentialOrder []string
}

// sessionEntry is one pairing session and the private ceremony bookkeeping.
type sessionEntry struct {
	session     PairingSession
	confirmedAt int
}

// credentialEntry is one minted device credential.
type credentialEntry struct {
	credential DeviceCredential
}

// DevicePairingLedger pairs devices with subjects through a claim, challenge
// and confirmation ceremony, then mints credentials that can be rotated or
// revoked.
type DevicePairingLedger struct {
	limits      PairingLimits
	mu          sync.Mutex
	now         int
	seq         uint64
	devices     map[string]*deviceEntry
	sessions    map[string]*sessionEntry
	userCodes   map[string]string
	credentials map[string]*credentialEntry
	stats       PairingStats
}

// NewDevicePairingLedger builds an empty ledger with the given bounds.
func NewDevicePairingLedger(limits PairingLimits) *DevicePairingLedger {
	return &DevicePairingLedger{
		limits:      limits,
		devices:     make(map[string]*deviceEntry),
		sessions:    make(map[string]*sessionEntry),
		userCodes:   make(map[string]string),
		credentials: make(map[string]*credentialEntry),
	}
}

// Retune replaces the bounds of the ledger.
func (l *DevicePairingLedger) Retune(limits PairingLimits) error {
	if !validPairingLimits(limits) {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = limits
	return nil
}

// Tuning returns the bounds the ledger was built with.
func (l *DevicePairingLedger) Tuning() PairingLimits {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.limits
}

// EnrollDevice registers one device that may offer pairing sessions.
func (l *DevicePairingLedger) EnrollDevice(device string) (DeviceView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if device == "" {
		return DeviceView{}, l.reject(ErrInvalidArgument)
	}
	if _, ok := l.devices[device]; ok {
		return DeviceView{}, l.reject(ErrDeviceExists)
	}
	if len(l.devices) >= l.limits.MaxDevices {
		return DeviceView{}, l.reject(ErrDeviceCap)
	}
	entry := &deviceEntry{
		view:        DeviceView{Device: device, State: DeviceActive},
		sessions:    make(map[string]bool),
		credentials: make(map[string]bool),
	}
	l.devices[device] = entry
	l.stats.Devices++
	return entry.view, nil
}

// DeviceAt returns the public view of one device.
func (l *DevicePairingLedger) DeviceAt(device string) (DeviceView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.devices[device]
	if !ok {
		return DeviceView{}, false
	}
	return entry.view, true
}

// RetireDevice retires one device that holds no live session and no live
// credential.
func (l *DevicePairingLedger) RetireDevice(device string) (DeviceView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.devices[device]
	if !ok {
		return DeviceView{}, l.reject(ErrDeviceUnknown)
	}
	if entry.view.State == DeviceRetired {
		return DeviceView{}, l.reject(ErrDeviceRetired)
	}
	if len(entry.sessions) > 0 || len(entry.credentials) > 0 {
		return DeviceView{}, l.reject(ErrDeviceBusy)
	}
	entry.view.State = DeviceRetired
	return entry.view, nil
}

// SessionAt returns the public view of one pairing session.
func (l *DevicePairingLedger) SessionAt(id string) (PairingSession, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.sessions[id]
	if !ok {
		return PairingSession{}, false
	}
	l.expireLocked(entry)
	return entry.session, true
}

// UserCodeAt returns the public view of one user code.
func (l *DevicePairingLedger) UserCodeAt(code string) (UserCodeView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	id, ok := l.userCodes[code]
	if !ok {
		return UserCodeView{}, false
	}
	entry := l.sessions[id]
	l.expireLocked(entry)
	session := entry.session
	return UserCodeView{Code: code, Device: session.Device, Scope: session.Scope, State: session.State}, true
}

// CredentialAt returns the public view of one device credential.
func (l *DevicePairingLedger) CredentialAt(id string) (DeviceCredential, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.credentials[id]
	if !ok {
		return DeviceCredential{}, false
	}
	return entry.credential, true
}

// CredentialsOf lists the credentials of one device in mint order.
func (l *DevicePairingLedger) CredentialsOf(device string) []DeviceCredential {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.devices[device]
	if !ok {
		return nil
	}
	credentials := make([]DeviceCredential, 0, len(entry.credentialOrder))
	for _, id := range entry.credentialOrder {
		credentials = append(credentials, l.credentials[id].credential)
	}
	return credentials
}

// Now reports the current logical tick.
func (l *DevicePairingLedger) Now() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now
}

// reject counts one rejected operation and returns the rejection error. The
// caller must hold the ledger lock.
func (l *DevicePairingLedger) reject(err error) error {
	l.stats.Rejects++
	return err
}

// nextID mints a unique identifier with the given prefix. The caller must
// hold the ledger lock.
func (l *DevicePairingLedger) nextID(prefix string) string {
	l.seq++
	return fmt.Sprintf("%s-%08x", prefix, l.seq)
}

// liveSessionState reports whether a session state still holds one of the
// device's in-flight session slots.
func liveSessionState(state string) bool {
	switch state {
	case SessionOffered, SessionClaimed, SessionChallenged, SessionConfirmed:
		return true
	}
	return false
}

// releaseSessionLocked drops one session from its device's in-flight set. The
// caller must hold the ledger lock.
func (l *DevicePairingLedger) releaseSessionLocked(session PairingSession) {
	device, ok := l.devices[session.Device]
	if !ok {
		return
	}
	delete(device.sessions, session.ID)
	device.view.Sessions = len(device.sessions)
}

// expireLocked flips one pre-confirmation session to the expired state once
// its lifetime has elapsed. The caller must hold the ledger lock.
func (l *DevicePairingLedger) expireLocked(entry *sessionEntry) {
	if !liveSessionState(entry.session.State) || entry.session.State == SessionConfirmed {
		return
	}
	if l.now < entry.session.ExpiresAt {
		return
	}
	entry.session.State = SessionExpired
	l.stats.Expired++
	l.releaseSessionLocked(entry.session)
}

// parseScope splits one space-separated scope and bounds its segment count.
func parseScope(scope string, maxSegments int) ([]string, error) {
	if scope == "" {
		return nil, ErrScopeInvalid
	}
	segments := strings.Split(scope, " ")
	if len(segments) > maxSegments {
		return nil, ErrScopeInvalid
	}
	for _, segment := range segments {
		if segment == "" {
			return nil, ErrScopeInvalid
		}
	}
	return segments, nil
}

// pairingPayload is the serialized form written by ExportSessions.
type pairingPayload struct {
	Limits      PairingLimits
	Now         int
	Seq         uint64
	Devices     []DeviceView
	Sessions    []sessionPayload
	Credentials []DeviceCredential
	Stats       PairingStats
}

// sessionPayload is one pairing session together with its private poll anchor.
type sessionPayload struct {
	Session     PairingSession
	ConfirmedAt int
}

// marshalPairingPayload encodes one pairing payload.
func marshalPairingPayload(payload pairingPayload) ([]byte, error) {
	return json.Marshal(payload)
}

// validPairingLimits reports whether the bounds are usable.
func validPairingLimits(limits PairingLimits) bool {
	return limits.MaxDevices > 0 &&
		limits.MaxSessionsPerDevice > 0 &&
		limits.MaxCredentials > 0 &&
		limits.MaxCredentialsPerDevice > 0 &&
		limits.MaxScopeSegments > 0 &&
		limits.ChallengeAttempts > 0 &&
		limits.PairingTTLTicks > 0 &&
		limits.PollIntervalTicks > 0
}

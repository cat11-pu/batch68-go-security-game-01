package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// CollectCredential converts one confirmed session into a credential bound to
// the claiming subject. The collecting device must own the session, the poll
// interval must have elapsed, and the requested scope must stay inside the
// scope offered at pairing.
func (l *DevicePairingLedger) CollectCredential(session, device, scope string) (DeviceCredential, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.sessions[session]
	if !ok {
		return DeviceCredential{}, l.reject(ErrSessionUnknown)
	}
	if entry.session.Device != device {
		return DeviceCredential{}, l.reject(ErrDeviceMismatch)
	}
	switch entry.session.State {
	case SessionConfirmed:
	case SessionConverted:
		return DeviceCredential{}, l.reject(ErrAlreadyCollected)
	case SessionDenied:
		return DeviceCredential{}, l.reject(ErrSessionDenied)
	case SessionExpired:
		return DeviceCredential{}, l.reject(ErrSessionExpired)
	default:
		return DeviceCredential{}, l.reject(ErrSessionState)
	}
	if l.now-entry.confirmedAt < l.limits.PollIntervalTicks {
		return DeviceCredential{}, l.reject(ErrPollTooSoon)
	}
	segments, err := parseScope(scope, l.limits.MaxScopeSegments)
	if err != nil {
		return DeviceCredential{}, l.reject(err)
	}
	offered := make(map[string]bool)
	for _, segment := range mustScope(entry.session.Scope) {
		offered[segment] = true
	}
	for _, segment := range segments {
		if !offered[segment] {
			return DeviceCredential{}, l.reject(ErrScopeExceeds)
		}
	}
	owner := l.devices[entry.session.Device]
	if l.stats.Credentials >= l.limits.MaxCredentials || len(owner.credentials) >= l.limits.MaxCredentialsPerDevice {
		return DeviceCredential{}, l.reject(ErrCredentialCap)
	}
	credential := DeviceCredential{
		ID:      l.nextID("credential"),
		Device:  entry.session.Device,
		Subject: entry.session.Claimer,
		Scope:   scope,
		Gen:     1,
		State:   CredentialMinted,
	}
	l.credentials[credential.ID] = &credentialEntry{credential: credential}
	owner.credentials[credential.ID] = true
	owner.credentialOrder = append(owner.credentialOrder, credential.ID)
	owner.view.Credentials = len(owner.credentials)
	entry.session.State = SessionConverted
	l.releaseSessionLocked(entry.session)
	l.stats.Credentials++
	l.stats.Converted++
	return credential, nil
}

// RotateCredential advances one credential to its next generation.
func (l *DevicePairingLedger) RotateCredential(credential string) (DeviceCredential, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.credentials[credential]
	if !ok {
		return DeviceCredential{}, l.reject(ErrCredentialUnknown)
	}
	if entry.credential.State == CredentialRevoked {
		return DeviceCredential{}, l.reject(ErrCredentialRevoked)
	}
	entry.credential.Gen++
	entry.credential.State = CredentialRotated
	l.stats.Rotations++
	return entry.credential, nil
}

// RevokeCredential revokes one credential.
func (l *DevicePairingLedger) RevokeCredential(credential string) (DeviceCredential, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.credentials[credential]
	if !ok {
		return DeviceCredential{}, l.reject(ErrCredentialUnknown)
	}
	if entry.credential.State == CredentialRevoked {
		return DeviceCredential{}, l.reject(ErrCredentialRevoked)
	}
	entry.credential.State = CredentialRevoked
	l.stats.Revoked++
	l.stats.Credentials--
	if owner, ok := l.devices[entry.credential.Device]; ok {
		delete(owner.credentials, credential)
		owner.view.Credentials = len(owner.credentials)
	}
	return entry.credential, nil
}

// Stats reports the counters of the ledger.
func (l *DevicePairingLedger) Stats() PairingStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.stats
}

// pairingEnvelope wraps one exported payload with its integrity checksum.
type pairingEnvelope struct {
	Payload  json.RawMessage
	Checksum string
}

// ExportSessions writes the ledger as an opaque payload.
func (l *DevicePairingLedger) ExportSessions() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	payload := pairingPayload{
		Limits: l.limits,
		Now:    l.now,
		Seq:    l.seq,
		Stats:  l.stats,
	}
	devices := make([]string, 0, len(l.devices))
	for device := range l.devices {
		devices = append(devices, device)
	}
	sort.Strings(devices)
	for _, device := range devices {
		entry := l.devices[device]
		payload.Devices = append(payload.Devices, entry.view)
		for _, id := range entry.credentialOrder {
			payload.Credentials = append(payload.Credentials, l.credentials[id].credential)
		}
	}
	sessions := make([]string, 0, len(l.sessions))
	for id := range l.sessions {
		sessions = append(sessions, id)
	}
	sort.Strings(sessions)
	for _, id := range sessions {
		entry := l.sessions[id]
		payload.Sessions = append(payload.Sessions, sessionPayload{Session: entry.session, ConfirmedAt: entry.confirmedAt})
	}
	inner, err := marshalPairingPayload(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(inner)
	return json.Marshal(pairingEnvelope{Payload: inner, Checksum: hex.EncodeToString(sum[:])})
}

// LoadSessions replaces the whole ledger state with one payload. A malformed
// payload is rejected without touching the current state.
func (l *DevicePairingLedger) LoadSessions(data []byte) error {
	var envelope pairingEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil || len(envelope.Payload) == 0 {
		return ErrBadLedger
	}
	sum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return ErrBadLedger
	}
	var payload pairingPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadLedger
	}
	devices, sessions, userCodes, credentials, err := rebuildPairingState(payload)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = payload.Limits
	l.now = payload.Now
	l.seq = payload.Seq
	l.devices = devices
	l.sessions = sessions
	l.userCodes = userCodes
	l.credentials = credentials
	l.stats = payload.Stats
	return nil
}

// rebuildPairingState validates one payload and builds the ledger maps it
// describes without touching any live ledger.
func rebuildPairingState(payload pairingPayload) (map[string]*deviceEntry, map[string]*sessionEntry, map[string]string, map[string]*credentialEntry, error) {
	if !validPairingLimits(payload.Limits) || payload.Now < 0 {
		return nil, nil, nil, nil, ErrBadLedger
	}
	stats := payload.Stats
	if stats.Devices < 0 || stats.Sessions < 0 || stats.Offered < 0 || stats.Claimed < 0 ||
		stats.Challenged < 0 || stats.Confirmed < 0 || stats.Converted < 0 || stats.Credentials < 0 ||
		stats.Rotations < 0 || stats.Revoked < 0 || stats.Expired < 0 || stats.ChallengeFailures < 0 ||
		stats.Rejects < 0 {
		return nil, nil, nil, nil, ErrBadLedger
	}
	devices := make(map[string]*deviceEntry, len(payload.Devices))
	for _, view := range payload.Devices {
		if view.Device == "" || (view.State != DeviceActive && view.State != DeviceRetired) {
			return nil, nil, nil, nil, ErrBadLedger
		}
		if _, dup := devices[view.Device]; dup {
			return nil, nil, nil, nil, ErrBadLedger
		}
		devices[view.Device] = &deviceEntry{
			view:        DeviceView{Device: view.Device, State: view.State},
			sessions:    make(map[string]bool),
			credentials: make(map[string]bool),
		}
	}
	sessions := make(map[string]*sessionEntry, len(payload.Sessions))
	userCodes := make(map[string]string, len(payload.Sessions))
	for _, record := range payload.Sessions {
		session := record.Session
		if session.ID == "" || session.UserCode == "" {
			return nil, nil, nil, nil, ErrBadLedger
		}
		if _, dup := sessions[session.ID]; dup {
			return nil, nil, nil, nil, ErrBadLedger
		}
		if _, dup := userCodes[session.UserCode]; dup {
			return nil, nil, nil, nil, ErrBadLedger
		}
		owner, ok := devices[session.Device]
		if !ok {
			return nil, nil, nil, nil, ErrBadLedger
		}
		switch session.State {
		case SessionOffered, SessionClaimed, SessionChallenged, SessionConfirmed,
			SessionConverted, SessionExpired, SessionDenied:
		default:
			return nil, nil, nil, nil, ErrBadLedger
		}
		if session.Attempts < 0 || session.Attempts > payload.Limits.ChallengeAttempts {
			return nil, nil, nil, nil, ErrBadLedger
		}
		sessions[session.ID] = &sessionEntry{session: session, confirmedAt: record.ConfirmedAt}
		userCodes[session.UserCode] = session.ID
		if liveSessionState(session.State) {
			owner.sessions[session.ID] = true
		}
	}
	credentials := make(map[string]*credentialEntry, len(payload.Credentials))
	for _, credential := range payload.Credentials {
		if credential.ID == "" || credential.Gen == 0 {
			return nil, nil, nil, nil, ErrBadLedger
		}
		if _, dup := credentials[credential.ID]; dup {
			return nil, nil, nil, nil, ErrBadLedger
		}
		owner, ok := devices[credential.Device]
		if !ok {
			return nil, nil, nil, nil, ErrBadLedger
		}
		switch credential.State {
		case CredentialMinted, CredentialRotated, CredentialRevoked:
		default:
			return nil, nil, nil, nil, ErrBadLedger
		}
		credentials[credential.ID] = &credentialEntry{credential: credential}
		owner.credentialOrder = append(owner.credentialOrder, credential.ID)
		if credential.State != CredentialRevoked {
			owner.credentials[credential.ID] = true
		}
	}
	for _, entry := range devices {
		entry.view.Sessions = len(entry.sessions)
		entry.view.Credentials = len(entry.credentials)
	}
	return devices, sessions, userCodes, credentials, nil
}

// mustScope splits one scope that was validated when it entered the ledger.
func mustScope(scope string) []string {
	segments, err := parseScope(scope, 1<<30)
	if err != nil {
		return nil
	}
	return segments
}

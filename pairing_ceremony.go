package task

// OfferPairing starts one pairing ceremony and returns the human-readable user
// code the subject must claim. The scope is a space-separated list of segments.
func (l *DevicePairingLedger) OfferPairing(device, scope string) (PairingSession, string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.devices[device]
	if !ok {
		return PairingSession{}, "", l.reject(ErrDeviceUnknown)
	}
	if entry.view.State == DeviceRetired {
		return PairingSession{}, "", l.reject(ErrDeviceRetired)
	}
	if _, err := parseScope(scope, l.limits.MaxScopeSegments); err != nil {
		return PairingSession{}, "", l.reject(err)
	}
	if len(entry.sessions) >= l.limits.MaxSessionsPerDevice {
		return PairingSession{}, "", l.reject(ErrSessionCap)
	}
	id := l.nextID("session")
	code := l.nextID("user-code")
	session := PairingSession{
		ID:        id,
		UserCode:  code,
		Device:    device,
		Scope:     scope,
		State:     SessionOffered,
		ExpiresAt: l.now + l.limits.PairingTTLTicks,
	}
	l.sessions[id] = &sessionEntry{session: session}
	l.userCodes[code] = id
	entry.sessions[id] = true
	entry.view.Sessions = len(entry.sessions)
	l.stats.Sessions++
	l.stats.Offered++
	return session, code, nil
}

// ClaimPairing binds one offered pairing session to a subject and issues the
// challenge nonce that the subject must echo back.
func (l *DevicePairingLedger) ClaimPairing(userCode, subject string) (PairingSession, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	id, ok := l.userCodes[userCode]
	if !ok {
		return PairingSession{}, l.reject(ErrUserCodeUnknown)
	}
	if subject == "" {
		return PairingSession{}, l.reject(ErrInvalidArgument)
	}
	entry := l.sessions[id]
	l.expireLocked(entry)
	switch entry.session.State {
	case SessionOffered:
	case SessionExpired:
		return PairingSession{}, l.reject(ErrSessionExpired)
	case SessionDenied:
		return PairingSession{}, l.reject(ErrSessionDenied)
	default:
		return PairingSession{}, l.reject(ErrSessionState)
	}
	entry.session.Claimer = subject
	entry.session.Nonce = l.nextID("nonce")
	entry.session.State = SessionClaimed
	l.stats.Claimed++
	return entry.session, nil
}

// AnswerChallenge verifies one challenge response. A wrong response consumes
// one challenge attempt; exhausting the attempts denies the session.
func (l *DevicePairingLedger) AnswerChallenge(userCode, nonce string) (PairingSession, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	id, ok := l.userCodes[userCode]
	if !ok {
		return PairingSession{}, l.reject(ErrUserCodeUnknown)
	}
	entry := l.sessions[id]
	l.expireLocked(entry)
	switch entry.session.State {
	case SessionClaimed:
	case SessionExpired:
		return PairingSession{}, l.reject(ErrSessionExpired)
	case SessionDenied:
		return PairingSession{}, l.reject(ErrSessionDenied)
	default:
		return PairingSession{}, l.reject(ErrSessionState)
	}
	if nonce == "" || nonce != entry.session.Nonce {
		entry.session.Attempts++
		l.stats.ChallengeFailures++
		if entry.session.Attempts >= l.limits.ChallengeAttempts {
			entry.session.State = SessionDenied
			l.releaseSessionLocked(entry.session)
			return PairingSession{}, l.reject(ErrChallengeExhausted)
		}
		return PairingSession{}, l.reject(ErrChallengeMismatch)
	}
	entry.session.State = SessionChallenged
	l.stats.Challenged++
	return entry.session, nil
}

// ConfirmPairing confirms a session whose challenge was answered.
func (l *DevicePairingLedger) ConfirmPairing(userCode string) (PairingSession, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	id, ok := l.userCodes[userCode]
	if !ok {
		return PairingSession{}, l.reject(ErrUserCodeUnknown)
	}
	entry := l.sessions[id]
	l.expireLocked(entry)
	switch entry.session.State {
	case SessionChallenged:
	case SessionExpired:
		return PairingSession{}, l.reject(ErrSessionExpired)
	case SessionDenied:
		return PairingSession{}, l.reject(ErrSessionDenied)
	case SessionOffered, SessionClaimed:
		return PairingSession{}, l.reject(ErrChallengePending)
	default:
		return PairingSession{}, l.reject(ErrSessionState)
	}
	entry.session.State = SessionConfirmed
	entry.confirmedAt = l.now
	l.stats.Confirmed++
	return entry.session, nil
}

// AdvanceClock moves the logical clock forward.
func (l *DevicePairingLedger) AdvanceClock(ticks int) error {
	if ticks < 0 {
		return ErrInvalidArgument
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now += ticks
	return nil
}

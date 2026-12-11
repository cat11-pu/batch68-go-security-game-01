package task

// OfferPairing starts one pairing ceremony and returns the human-readable user
// code the subject must claim. The scope is a space-separated list of segments.
func (l *DevicePairingLedger) OfferPairing(device, scope string) (PairingSession, string, error) {
	return PairingSession{}, "", errNotImplemented
}

// ClaimPairing binds one offered pairing session to a subject and issues the
// challenge nonce that the subject must echo back.
func (l *DevicePairingLedger) ClaimPairing(userCode, subject string) (PairingSession, error) {
	return PairingSession{}, errNotImplemented
}

// AnswerChallenge verifies one challenge response. A wrong response consumes
// one challenge attempt; exhausting the attempts denies the session.
func (l *DevicePairingLedger) AnswerChallenge(userCode, nonce string) (PairingSession, error) {
	return PairingSession{}, errNotImplemented
}

// ConfirmPairing confirms a session whose challenge was answered.
func (l *DevicePairingLedger) ConfirmPairing(userCode string) (PairingSession, error) {
	return PairingSession{}, errNotImplemented
}

// AdvanceClock moves the logical clock forward.
func (l *DevicePairingLedger) AdvanceClock(ticks int) error {
	return errNotImplemented
}

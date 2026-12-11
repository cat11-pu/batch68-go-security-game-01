package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-security-oauth-device-code-grant"
)

func testPairingLimits() impl.PairingLimits {
	return impl.PairingLimits{
		MaxDevices:              8,
		MaxSessionsPerDevice:    4,
		MaxCredentials:          12,
		MaxCredentialsPerDevice: 3,
		MaxScopeSegments:        3,
		ChallengeAttempts:       2,
		PairingTTLTicks:         10,
		PollIntervalTicks:       2,
	}
}

func enrollTestDevice(t *testing.T, l *impl.DevicePairingLedger, device string) impl.DeviceView {
	t.Helper()
	view, err := l.EnrollDevice(device)
	if err != nil {
		t.Fatalf("EnrollDevice(%q): %v", device, err)
	}
	return view
}

func offerTestPairing(t *testing.T, l *impl.DevicePairingLedger, device, scope string) (impl.PairingSession, string) {
	t.Helper()
	session, code, err := l.OfferPairing(device, scope)
	if err != nil {
		t.Fatalf("OfferPairing(%q,%q): %v", device, scope, err)
	}
	return session, code
}

func confirmTestPairing(t *testing.T, l *impl.DevicePairingLedger, device, scope, subject string) (impl.PairingSession, string) {
	t.Helper()
	_, code := offerTestPairing(t, l, device, scope)
	claimed, err := l.ClaimPairing(code, subject)
	if err != nil {
		t.Fatalf("ClaimPairing(%q,%q): %v", code, subject, err)
	}
	if _, err := l.AnswerChallenge(code, claimed.Nonce); err != nil {
		t.Fatalf("AnswerChallenge(%q): %v", code, err)
	}
	confirmed, err := l.ConfirmPairing(code)
	if err != nil {
		t.Fatalf("ConfirmPairing(%q): %v", code, err)
	}
	return confirmed, code
}

func completeTestPairing(t *testing.T, l *impl.DevicePairingLedger, device, scope, subject string) (impl.PairingSession, impl.DeviceCredential) {
	t.Helper()
	session, _ := confirmTestPairing(t, l, device, scope, subject)
	if err := l.AdvanceClock(l.Tuning().PollIntervalTicks); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	credential, err := l.CollectCredential(session.ID, device, scope)
	if err != nil {
		t.Fatalf("CollectCredential(%q): %v", session.ID, err)
	}
	return session, credential
}

func TestRetuneAdoptsPairingBounds(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	if got := l.Tuning(); got != testPairingLimits() {
		t.Fatalf("Tuning() = %+v, want %+v", got, testPairingLimits())
	}
	next := impl.PairingLimits{
		MaxDevices:              10,
		MaxSessionsPerDevice:    5,
		MaxCredentials:          16,
		MaxCredentialsPerDevice: 4,
		MaxScopeSegments:        4,
		ChallengeAttempts:       3,
		PairingTTLTicks:         12,
		PollIntervalTicks:       3,
	}
	if err := l.Retune(next); err != nil {
		t.Fatalf("Retune: %v", err)
	}
	if got := l.Tuning(); got != next {
		t.Fatalf("Tuning() after Retune = %+v, want %+v", got, next)
	}
	bad := next
	bad.PollIntervalTicks = 0
	if err := l.Retune(bad); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Retune with a zero poll interval = %v, want ErrInvalidArgument", err)
	}
	if got := l.Tuning(); got != next {
		t.Fatalf("Tuning() after a rejected Retune = %+v, want the previous bounds %+v", got, next)
	}
	if stats := l.Stats(); stats.Devices != 0 || stats.Sessions != 0 || stats.Credentials != 0 {
		t.Fatalf("Stats() = %+v, want an empty ledger", stats)
	}
	if now := l.Now(); now != 0 {
		t.Fatalf("Now() = %d, want 0", now)
	}
}

func TestRetuneRejectsInvalidBounds(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	bad := []impl.PairingLimits{
		{MaxDevices: 0, MaxSessionsPerDevice: 4, MaxCredentials: 12, MaxCredentialsPerDevice: 3, MaxScopeSegments: 3, ChallengeAttempts: 2, PairingTTLTicks: 10, PollIntervalTicks: 2},
		{MaxDevices: 8, MaxSessionsPerDevice: 0, MaxCredentials: 12, MaxCredentialsPerDevice: 3, MaxScopeSegments: 3, ChallengeAttempts: 2, PairingTTLTicks: 10, PollIntervalTicks: 2},
		{MaxDevices: 8, MaxSessionsPerDevice: 4, MaxCredentials: 0, MaxCredentialsPerDevice: 3, MaxScopeSegments: 3, ChallengeAttempts: 2, PairingTTLTicks: 10, PollIntervalTicks: 2},
		{MaxDevices: 8, MaxSessionsPerDevice: 4, MaxCredentials: 12, MaxCredentialsPerDevice: 0, MaxScopeSegments: 3, ChallengeAttempts: 2, PairingTTLTicks: 10, PollIntervalTicks: 2},
		{MaxDevices: 8, MaxSessionsPerDevice: 4, MaxCredentials: 12, MaxCredentialsPerDevice: 3, MaxScopeSegments: 0, ChallengeAttempts: 2, PairingTTLTicks: 10, PollIntervalTicks: 2},
		{MaxDevices: 8, MaxSessionsPerDevice: 4, MaxCredentials: 12, MaxCredentialsPerDevice: 3, MaxScopeSegments: 3, ChallengeAttempts: 0, PairingTTLTicks: 10, PollIntervalTicks: 2},
		{MaxDevices: 8, MaxSessionsPerDevice: 4, MaxCredentials: 12, MaxCredentialsPerDevice: 3, MaxScopeSegments: 3, ChallengeAttempts: 2, PairingTTLTicks: 0, PollIntervalTicks: 2},
		{MaxDevices: 8, MaxSessionsPerDevice: 4, MaxCredentials: 12, MaxCredentialsPerDevice: 3, MaxScopeSegments: 3, ChallengeAttempts: 2, PairingTTLTicks: 10, PollIntervalTicks: 0},
	}
	for i, limits := range bad {
		if err := l.Retune(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: Retune(%+v) = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := l.Tuning(); got != testPairingLimits() {
		t.Fatalf("Tuning() = %+v, want the original bounds", got)
	}
}

func TestEnrollDeviceReportsActive(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	view := enrollTestDevice(t, l, "device-a")
	want := impl.DeviceView{Device: "device-a", State: impl.DeviceActive, Sessions: 0, Credentials: 0}
	if view != want {
		t.Fatalf("EnrollDevice = %+v, want %+v", view, want)
	}
	if stored, ok := l.DeviceAt("device-a"); !ok || stored != want {
		t.Fatalf("DeviceAt = %+v/%v, want the enrolled device", stored, ok)
	}
	if stats := l.Stats(); stats.Devices != 1 || stats.Sessions != 0 {
		t.Fatalf("Stats() = %+v, want one device", stats)
	}
	if _, err := l.EnrollDevice(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty device error = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.EnrollDevice("device-a"); !errors.Is(err, impl.ErrDeviceExists) {
		t.Fatalf("duplicate device error = %v, want ErrDeviceExists", err)
	}
	retired, err := l.RetireDevice("device-a")
	if err != nil {
		t.Fatalf("RetireDevice: %v", err)
	}
	if retired.State != impl.DeviceRetired {
		t.Fatalf("RetireDevice = %+v, want a retired device", retired)
	}
	if _, _, err := l.OfferPairing("device-a", "profile.read"); !errors.Is(err, impl.ErrDeviceRetired) {
		t.Fatalf("pairing on a retired device = %v, want ErrDeviceRetired", err)
	}
	if _, err := l.RetireDevice("device-a"); !errors.Is(err, impl.ErrDeviceRetired) {
		t.Fatalf("retiring a retired device = %v, want ErrDeviceRetired", err)
	}
}

func TestOfferPairingIssuesUserCode(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	session, code := offerTestPairing(t, l, "device-a", "profile.read billing.read")
	if session.ID == "" || code == "" {
		t.Fatalf("OfferPairing = %+v/%q, want a session id and a user code", session, code)
	}
	if session.Device != "device-a" || session.Scope != "profile.read billing.read" || session.State != impl.SessionOffered {
		t.Fatalf("OfferPairing = %+v, want an offered session for the requested scope", session)
	}
	if session.Claimer != "" || session.Nonce != "" || session.Attempts != 0 {
		t.Fatalf("OfferPairing = %+v, want no claimer, nonce or attempts yet", session)
	}
	if session.ExpiresAt != l.Now()+testPairingLimits().PairingTTLTicks {
		t.Fatalf("OfferPairing expires at %d, want %d", session.ExpiresAt, l.Now()+testPairingLimits().PairingTTLTicks)
	}
	if stored, ok := l.SessionAt(session.ID); !ok || stored != session {
		t.Fatalf("SessionAt = %+v/%v, want the offered session", stored, ok)
	}
	usercode, ok := l.UserCodeAt(code)
	want := impl.UserCodeView{Code: code, Device: "device-a", Scope: "profile.read billing.read", State: impl.SessionOffered}
	if !ok || usercode != want {
		t.Fatalf("UserCodeAt = %+v/%v, want %+v", usercode, ok, want)
	}
	if stats := l.Stats(); stats.Sessions != 1 || stats.Offered != 1 {
		t.Fatalf("Stats() = %+v, want one offered session", stats)
	}
	if _, _, err := l.OfferPairing("device-a", "a b c d"); !errors.Is(err, impl.ErrScopeInvalid) {
		t.Fatalf("offer with too many scope segments = %v, want ErrScopeInvalid", err)
	}
	if _, _, err := l.OfferPairing("device-a", ""); !errors.Is(err, impl.ErrScopeInvalid) {
		t.Fatalf("offer with an empty scope = %v, want ErrScopeInvalid", err)
	}
	if _, _, err := l.OfferPairing("ghost", "profile.read"); !errors.Is(err, impl.ErrDeviceUnknown) {
		t.Fatalf("offer on an unknown device = %v, want ErrDeviceUnknown", err)
	}
}

func TestClaimAnswerConfirmCeremony(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	session, code := offerTestPairing(t, l, "device-a", "profile.read billing.read")
	claimed, err := l.ClaimPairing(code, "alice")
	if err != nil {
		t.Fatalf("ClaimPairing: %v", err)
	}
	if claimed.State != impl.SessionClaimed || claimed.Claimer != "alice" || claimed.Nonce == "" || claimed.Attempts != 0 {
		t.Fatalf("ClaimPairing = %+v, want a claimed session with a challenge nonce", claimed)
	}
	if _, err := l.AnswerChallenge(code, "000000"); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("wrong challenge = %v, want ErrChallengeMismatch", err)
	}
	stored, ok := l.SessionAt(session.ID)
	if !ok || stored.State != impl.SessionClaimed || stored.Attempts != 1 {
		t.Fatalf("SessionAt after a wrong challenge = %+v/%v, want one counted attempt", stored, ok)
	}
	challenged, err := l.AnswerChallenge(code, claimed.Nonce)
	if err != nil {
		t.Fatalf("AnswerChallenge: %v", err)
	}
	if challenged.State != impl.SessionChallenged {
		t.Fatalf("AnswerChallenge = %+v, want the challenged state", challenged)
	}
	confirmed, err := l.ConfirmPairing(code)
	if err != nil {
		t.Fatalf("ConfirmPairing: %v", err)
	}
	if confirmed.State != impl.SessionConfirmed || confirmed.Claimer != "alice" {
		t.Fatalf("ConfirmPairing = %+v, want a confirmed session for alice", confirmed)
	}
	if _, err := l.ConfirmPairing(code); !errors.Is(err, impl.ErrSessionState) {
		t.Fatalf("second confirmation = %v, want ErrSessionState", err)
	}
	if stats := l.Stats(); stats.Offered != 1 || stats.Claimed != 1 || stats.Challenged != 1 || stats.Confirmed != 1 || stats.ChallengeFailures != 1 {
		t.Fatalf("Stats() = %+v, want one ceremony and one challenge failure", stats)
	}
}

func TestCollectMintsBoundCredential(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	session, credential := completeTestPairing(t, l, "device-a", "profile.read billing.read", "alice")
	if credential.ID == "" {
		t.Fatal("CollectCredential returned an empty credential id")
	}
	if credential.Device != "device-a" || credential.Subject != "alice" || credential.Scope != "profile.read billing.read" || credential.Gen != 1 || credential.State != impl.CredentialMinted {
		t.Fatalf("CollectCredential = %+v, want a minted generation-one credential bound to alice", credential)
	}
	stored, ok := l.CredentialAt(credential.ID)
	if !ok || stored != credential {
		t.Fatalf("CredentialAt = %+v/%v, want the minted credential", stored, ok)
	}
	list := l.CredentialsOf("device-a")
	if len(list) != 1 || list[0] != credential {
		t.Fatalf("CredentialsOf = %+v, want the minted credential", list)
	}
	converted, ok := l.SessionAt(session.ID)
	if !ok || converted.State != impl.SessionConverted {
		t.Fatalf("SessionAt = %+v/%v, want the converted session", converted, ok)
	}
	device, ok := l.DeviceAt("device-a")
	if !ok || device.Credentials != 1 || device.Sessions != 0 {
		t.Fatalf("DeviceAt = %+v/%v, want one credential and no live session", device, ok)
	}
	if stats := l.Stats(); stats.Credentials != 1 || stats.Converted != 1 || stats.Confirmed != 1 {
		t.Fatalf("Stats() = %+v, want one converted session and one credential", stats)
	}
}

func TestRotateAndRevokeCredential(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	_, credential := completeTestPairing(t, l, "device-a", "profile.read", "alice")
	rotated, err := l.RotateCredential(credential.ID)
	if err != nil {
		t.Fatalf("RotateCredential: %v", err)
	}
	if rotated.Gen != 2 || rotated.State != impl.CredentialRotated || rotated.ID != credential.ID {
		t.Fatalf("RotateCredential = %+v, want generation two of the same credential", rotated)
	}
	rotated, err = l.RotateCredential(credential.ID)
	if err != nil {
		t.Fatalf("second RotateCredential: %v", err)
	}
	if rotated.Gen != 3 {
		t.Fatalf("second RotateCredential generation = %d, want 3", rotated.Gen)
	}
	revoked, err := l.RevokeCredential(credential.ID)
	if err != nil {
		t.Fatalf("RevokeCredential: %v", err)
	}
	if revoked.State != impl.CredentialRevoked {
		t.Fatalf("RevokeCredential = %+v, want the revoked state", revoked)
	}
	if _, err := l.RotateCredential(credential.ID); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("rotating a revoked credential = %v, want ErrCredentialRevoked", err)
	}
	if _, err := l.RevokeCredential(credential.ID); !errors.Is(err, impl.ErrCredentialRevoked) {
		t.Fatalf("revoking twice = %v, want ErrCredentialRevoked", err)
	}
	if stats := l.Stats(); stats.Rotations != 2 || stats.Revoked != 1 {
		t.Fatalf("Stats() = %+v, want two rotations and one revocation", stats)
	}
}

func TestConfirmRequiresChallenge(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	session, code := offerTestPairing(t, l, "device-a", "profile.read")
	if _, err := l.ConfirmPairing(code); !errors.Is(err, impl.ErrChallengePending) {
		t.Fatalf("confirming an offered session = %v, want ErrChallengePending", err)
	}
	if _, err := l.ClaimPairing(code, "alice"); err != nil {
		t.Fatalf("ClaimPairing: %v", err)
	}
	if _, err := l.ConfirmPairing(code); !errors.Is(err, impl.ErrChallengePending) {
		t.Fatalf("confirming a claimed session = %v, want ErrChallengePending", err)
	}
	stored, ok := l.SessionAt(session.ID)
	if !ok || stored.State != impl.SessionClaimed {
		t.Fatalf("SessionAt = %+v/%v, want the claimed session preserved", stored, ok)
	}
}

func TestCollectRejectsWrongDeviceAndScope(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	enrollTestDevice(t, l, "device-b")
	session, _ := confirmTestPairing(t, l, "device-a", "profile.read billing.read", "alice")
	if err := l.AdvanceClock(testPairingLimits().PollIntervalTicks); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	if _, err := l.CollectCredential(session.ID, "device-b", "profile.read"); !errors.Is(err, impl.ErrDeviceMismatch) {
		t.Fatalf("collecting from another device = %v, want ErrDeviceMismatch", err)
	}
	if _, err := l.CollectCredential(session.ID, "device-a", "profile.read billing.write"); !errors.Is(err, impl.ErrScopeExceeds) {
		t.Fatalf("collecting with a wider scope = %v, want ErrScopeExceeds", err)
	}
	if stored, ok := l.SessionAt(session.ID); !ok || stored.State != impl.SessionConfirmed {
		t.Fatalf("SessionAt = %+v/%v, want the session still confirmed", stored, ok)
	}
	credential, err := l.CollectCredential(session.ID, "device-a", "profile.read")
	if err != nil {
		t.Fatalf("CollectCredential after rejected attempts: %v", err)
	}
	if credential.Scope != "profile.read" || credential.Subject != "alice" {
		t.Fatalf("CollectCredential = %+v, want the narrower scope bound to alice", credential)
	}
}

func TestCollectRejectsTooSoonAndSecondTime(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	session, _ := confirmTestPairing(t, l, "device-a", "profile.read", "alice")
	if _, err := l.CollectCredential(session.ID, "device-a", "profile.read"); !errors.Is(err, impl.ErrPollTooSoon) {
		t.Fatalf("collecting before the poll interval = %v, want ErrPollTooSoon", err)
	}
	if err := l.AdvanceClock(testPairingLimits().PollIntervalTicks); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	if _, err := l.CollectCredential(session.ID, "device-a", "profile.read"); err != nil {
		t.Fatalf("CollectCredential: %v", err)
	}
	if _, err := l.CollectCredential(session.ID, "device-a", "profile.read"); !errors.Is(err, impl.ErrAlreadyCollected) {
		t.Fatalf("collecting twice = %v, want ErrAlreadyCollected", err)
	}
	if stats := l.Stats(); stats.Credentials != 1 || stats.Rejects < 2 {
		t.Fatalf("Stats() = %+v, want one credential and at least two rejections", stats)
	}
}

func TestSessionExpiryAndChallengeExhausted(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	expired, expiredCode := offerTestPairing(t, l, "device-a", "profile.read")
	if err := l.AdvanceClock(testPairingLimits().PairingTTLTicks + 1); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	if _, err := l.ClaimPairing(expiredCode, "alice"); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("claiming an expired session = %v, want ErrSessionExpired", err)
	}
	if stored, ok := l.SessionAt(expired.ID); !ok || stored.State != impl.SessionExpired {
		t.Fatalf("SessionAt = %+v/%v, want the expired session", stored, ok)
	}
	if view, ok := l.UserCodeAt(expiredCode); !ok || view.State != impl.SessionExpired {
		t.Fatalf("UserCodeAt = %+v/%v, want the expired state", view, ok)
	}

	_, code := offerTestPairing(t, l, "device-a", "profile.read")
	claimed, err := l.ClaimPairing(code, "alice")
	if err != nil {
		t.Fatalf("ClaimPairing: %v", err)
	}
	if _, err := l.AnswerChallenge(code, "000000"); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("first wrong challenge = %v, want ErrChallengeMismatch", err)
	}
	if _, err := l.AnswerChallenge(code, "999999"); !errors.Is(err, impl.ErrChallengeExhausted) {
		t.Fatalf("second wrong challenge = %v, want ErrChallengeExhausted", err)
	}
	denied, ok := l.SessionAt(claimed.ID)
	if !ok || denied.State != impl.SessionDenied || denied.Attempts != testPairingLimits().ChallengeAttempts {
		t.Fatalf("SessionAt = %+v/%v, want a denied session with two attempts", denied, ok)
	}
	if _, err := l.ConfirmPairing(code); !errors.Is(err, impl.ErrSessionDenied) {
		t.Fatalf("confirming a denied session = %v, want ErrSessionDenied", err)
	}
	if _, err := l.AnswerChallenge(code, claimed.Nonce); !errors.Is(err, impl.ErrSessionDenied) {
		t.Fatalf("answering a denied session = %v, want ErrSessionDenied", err)
	}
	if stats := l.Stats(); stats.Expired != 1 || stats.ChallengeFailures != 2 {
		t.Fatalf("Stats() = %+v, want one expired session and two challenge failures", stats)
	}
}

func TestSessionCapPerDevice(t *testing.T) {
	limits := testPairingLimits()
	limits.MaxSessionsPerDevice = 2
	l := impl.NewDevicePairingLedger(limits)
	enrollTestDevice(t, l, "device-a")
	offerTestPairing(t, l, "device-a", "profile.read")
	offerTestPairing(t, l, "device-a", "billing.read")
	if _, _, err := l.OfferPairing("device-a", "profile.read"); !errors.Is(err, impl.ErrSessionCap) {
		t.Fatalf("offer over the session cap = %v, want ErrSessionCap", err)
	}
	if stats := l.Stats(); stats.Sessions != 2 || stats.Offered != 2 {
		t.Fatalf("Stats() = %+v, want two offered sessions", stats)
	}
}

func TestCredentialCapPerDevice(t *testing.T) {
	limits := testPairingLimits()
	limits.MaxCredentialsPerDevice = 2
	l := impl.NewDevicePairingLedger(limits)
	enrollTestDevice(t, l, "device-a")
	completeTestPairing(t, l, "device-a", "profile.read", "alice")
	completeTestPairing(t, l, "device-a", "billing.read", "alice")
	session, code := offerTestPairing(t, l, "device-a", "profile.read")
	claimed, err := l.ClaimPairing(code, "alice")
	if err != nil {
		t.Fatalf("ClaimPairing: %v", err)
	}
	if _, err := l.AnswerChallenge(code, claimed.Nonce); err != nil {
		t.Fatalf("AnswerChallenge: %v", err)
	}
	if _, err := l.ConfirmPairing(code); err != nil {
		t.Fatalf("ConfirmPairing: %v", err)
	}
	if err := l.AdvanceClock(limits.PollIntervalTicks); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	if _, err := l.CollectCredential(session.ID, "device-a", "profile.read"); !errors.Is(err, impl.ErrCredentialCap) {
		t.Fatalf("collecting over the credential cap = %v, want ErrCredentialCap", err)
	}
	device, ok := l.DeviceAt("device-a")
	if !ok || device.Credentials != 2 {
		t.Fatalf("DeviceAt = %+v/%v, want two credentials", device, ok)
	}
	if stats := l.Stats(); stats.Credentials != 2 {
		t.Fatalf("Stats() = %+v, want two credentials", stats)
	}
}

func TestExportSessionsRoundTripKeepsCeremonyState(t *testing.T) {
	l := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, l, "device-a")
	claimedSession, claimedCode := offerTestPairing(t, l, "device-a", "profile.read billing.read")
	claimed, err := l.ClaimPairing(claimedCode, "alice")
	if err != nil {
		t.Fatalf("ClaimPairing: %v", err)
	}
	if _, err := l.AnswerChallenge(claimedCode, "000000"); !errors.Is(err, impl.ErrChallengeMismatch) {
		t.Fatalf("wrong challenge = %v, want ErrChallengeMismatch", err)
	}
	confirmedSession, _ := confirmTestPairing(t, l, "device-a", "profile.read", "alice")
	if err := l.AdvanceClock(2); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	credential, err := l.CollectCredential(confirmedSession.ID, "device-a", "profile.read")
	if err != nil {
		t.Fatalf("CollectCredential: %v", err)
	}
	if err := l.AdvanceClock(1); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	data, err := l.ExportSessions()
	if err != nil {
		t.Fatalf("ExportSessions: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("ExportSessions returned an empty payload")
	}

	target := impl.NewDevicePairingLedger(impl.PairingLimits{
		MaxDevices:              1,
		MaxSessionsPerDevice:    1,
		MaxCredentials:          1,
		MaxCredentialsPerDevice: 1,
		MaxScopeSegments:        1,
		ChallengeAttempts:       1,
		PairingTTLTicks:         1,
		PollIntervalTicks:       1,
	})
	enrollTestDevice(t, target, "ghost")
	if err := target.LoadSessions(data); err != nil {
		t.Fatalf("LoadSessions: %v", err)
	}
	if got := target.Tuning(); got != testPairingLimits() {
		t.Fatalf("Tuning() after LoadSessions = %+v, want %+v", got, testPairingLimits())
	}
	if now := target.Now(); now != 3 {
		t.Fatalf("Now() after LoadSessions = %d, want 3", now)
	}
	if _, ok := target.DeviceAt("ghost"); ok {
		t.Fatal("LoadSessions kept a device that was not in the payload")
	}
	stored, ok := target.SessionAt(claimedSession.ID)
	if !ok || stored.State != impl.SessionClaimed || stored.Claimer != "alice" || stored.Attempts != 1 || stored.Nonce != claimed.Nonce {
		t.Fatalf("SessionAt after LoadSessions = %+v/%v, want the claimed ceremony state", stored, ok)
	}
	converted, ok := target.SessionAt(confirmedSession.ID)
	if !ok || converted.State != impl.SessionConverted {
		t.Fatalf("SessionAt(confirmed) after LoadSessions = %+v/%v, want the converted session", converted, ok)
	}
	loaded, ok := target.CredentialAt(credential.ID)
	if !ok || loaded.Subject != "alice" || loaded.Scope != "profile.read" || loaded.Gen != 1 {
		t.Fatalf("CredentialAt after LoadSessions = %+v/%v, want the minted credential", loaded, ok)
	}
	device, ok := target.DeviceAt("device-a")
	if !ok || device.Credentials != 1 || device.Sessions != 1 {
		t.Fatalf("DeviceAt after LoadSessions = %+v/%v, want one credential and one live session", device, ok)
	}
	challenged, err := target.AnswerChallenge(claimed.UserCode, claimed.Nonce)
	if err != nil {
		t.Fatalf("AnswerChallenge after LoadSessions: %v", err)
	}
	if challenged.State != impl.SessionChallenged {
		t.Fatalf("AnswerChallenge after LoadSessions = %+v, want the challenged state", challenged)
	}
	if _, err := target.ConfirmPairing(claimed.UserCode); err != nil {
		t.Fatalf("ConfirmPairing after LoadSessions: %v", err)
	}
	if err := target.AdvanceClock(testPairingLimits().PollIntervalTicks); err != nil {
		t.Fatalf("AdvanceClock after LoadSessions: %v", err)
	}
	resumed, err := target.CollectCredential(claimedSession.ID, "device-a", "profile.read")
	if err != nil {
		t.Fatalf("CollectCredential after LoadSessions: %v", err)
	}
	if resumed.Subject != "alice" || resumed.Scope != "profile.read" {
		t.Fatalf("CollectCredential after LoadSessions = %+v, want the resumed credential", resumed)
	}
	if stats := target.Stats(); stats.Credentials != 2 || stats.Converted != 2 || stats.ChallengeFailures != 1 {
		t.Fatalf("Stats() after LoadSessions = %+v, want two credentials and one challenge failure", stats)
	}
}

func TestLoadSessionsRejectsMalformedPayload(t *testing.T) {
	source := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, source, "device-a")
	offerTestPairing(t, source, "device-a", "profile.read")
	data, err := source.ExportSessions()
	if err != nil {
		t.Fatalf("ExportSessions: %v", err)
	}
	corrupt := append([]byte(nil), data...)
	corrupt[len(corrupt)/2] ^= 0xff
	bad := [][]byte{
		nil,
		{},
		[]byte("not-a-pairing-ledger"),
		data[:len(data)/2],
		corrupt,
		append([]byte{0}, data...),
	}
	target := impl.NewDevicePairingLedger(testPairingLimits())
	enrollTestDevice(t, target, "ghost")
	for i, payload := range bad {
		if err := target.LoadSessions(payload); !errors.Is(err, impl.ErrBadLedger) {
			t.Fatalf("LoadSessions(payload %d) = %v, want ErrBadLedger", i, err)
		}
		if _, ok := target.DeviceAt("ghost"); !ok {
			t.Fatalf("rejected payload %d removed the existing device", i)
		}
		if _, ok := target.DeviceAt("device-a"); ok {
			t.Fatalf("rejected payload %d installed the payload devices", i)
		}
		if now := target.Now(); now != 0 {
			t.Fatalf("Now() after rejected payload %d = %d, want 0", i, now)
		}
	}
}

func TestConcurrentDistinctSessionsCollect(t *testing.T) {
	limits := testPairingLimits()
	limits.MaxDevices = 10
	limits.MaxCredentials = 16
	limits.MaxCredentialsPerDevice = 2
	limits.MaxSessionsPerDevice = 2
	l := impl.NewDevicePairingLedger(limits)
	const workers = 8
	sessions := make([]impl.PairingSession, workers)
	for i := 0; i < workers; i++ {
		device := fmt.Sprintf("device-%02d", i)
		enrollTestDevice(t, l, device)
		session, _ := confirmTestPairing(t, l, device, "profile.read", "alice")
		sessions[i] = session
	}
	if err := l.AdvanceClock(limits.PollIntervalTicks); err != nil {
		t.Fatalf("AdvanceClock: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = l.CollectCredential(sessions[i].ID, fmt.Sprintf("device-%02d", i), "profile.read")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("collection %d failed: %v", i, err)
		}
	}
	if stats := l.Stats(); stats.Credentials != workers || stats.Converted != workers || stats.Rejects != 0 {
		t.Fatalf("Stats() = %+v, want %d credentials without rejection", stats, workers)
	}
	for i := 0; i < workers; i++ {
		device := fmt.Sprintf("device-%02d", i)
		view, ok := l.DeviceAt(device)
		if !ok || view.Credentials != 1 || view.Sessions != 0 {
			t.Fatalf("DeviceAt(%s) = %+v/%v, want one credential and no live session", device, view, ok)
		}
		if list := l.CredentialsOf(device); len(list) != 1 || list[0].Subject != "alice" {
			t.Fatalf("CredentialsOf(%s) = %+v, want one credential for alice", device, list)
		}
	}
}

package task

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the referral hop broker.
var (
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrLimitsShrink         = errors.New("limits below live usage")
	ErrDirectoryExists      = errors.New("directory already anchored")
	ErrDirectoryUnknown     = errors.New("directory not anchored")
	ErrDirectoryRetired     = errors.New("directory retired")
	ErrDirectoryQuarantined = errors.New("directory quarantined")
	ErrDirectoryCap         = errors.New("directory capacity exhausted")
	ErrPrincipalExists      = errors.New("principal already enrolled")
	ErrPrincipalUnknown     = errors.New("principal not enrolled")
	ErrPrincipalLocked      = errors.New("principal locked")
	ErrPrincipalCap         = errors.New("principal capacity exhausted")
	ErrCredentialRejected   = errors.New("credential rejected")
	ErrSessionUnknown       = errors.New("bind session not found")
	ErrSessionClosed        = errors.New("bind session already closed")
	ErrSessionCap           = errors.New("bind session capacity exhausted")
	ErrTicketUnknown        = errors.New("continuation ticket not found")
	ErrTicketConsumed       = errors.New("continuation ticket already consumed")
	ErrTicketCap            = errors.New("continuation ticket capacity exhausted")
	ErrAnchorStale          = errors.New("continuation ticket belongs to an old anchor revision")
	ErrHopBudget            = errors.New("bind session hop budget exhausted")
	ErrBadLedger            = errors.New("malformed referral ledger")
)

// Directory, session, ticket and principal states kept by the broker.
const (
	DirectoryAnchored    = "anchored"
	DirectoryQuarantined = "quarantined"
	DirectoryRetired     = "retired"
	SessionOpen          = "open"
	SessionFollowing     = "following"
	SessionSettled       = "settled"
	SessionAbandoned     = "abandoned"
	ContinuationMinted   = "minted"
	ContinuationConsumed = "consumed"
	PrincipalEnrolled    = "enrolled"
	PrincipalLocked      = "locked"
)

// BindLimits bounds one referral hop broker. MaxHops is the hop budget granted
// to each bind session, and MaxTickets caps continuation tickets that have
// been minted but not consumed.
type BindLimits struct {
	MaxDirectories            int
	MaxPrincipalsPerDirectory int
	MaxSessions               int
	MaxHops                   int
	MaxTickets                int
}

// AnchorView is the externally visible state of one directory anchor. The
// revision advances only through an explicit anchor rotation.
type AnchorView struct {
	ID         string
	Revision   int
	State      string
	Principals int
	Sessions   int
}

// SessionView is one bind session opened against a directory root.
type SessionView struct {
	ID        string
	Directory string
	DN        string
	State     string
	Hops      int
	HopBudget int
}

// ContinuationView is one single-use ticket that carries a bind session to the
// next directory.
type ContinuationView struct {
	ID             string
	Session        string
	Directory      string
	DN             string
	State          string
	AnchorRevision int
}

// HopView is the outcome of following one continuation ticket.
type HopView struct {
	Directory string
	DN        string
	Ordinal   int
}

// BindOutcome is the final resolution of one bind session.
type BindOutcome struct {
	Session   string
	Directory string
	DN        string
	Hops      int
	Revision  int
}

// principalEntry keeps one enrolled principal and its locked state.
type principalEntry struct {
	secret string
	state  string
}

// directoryEntry keeps one directory anchor and its principals.
type directoryEntry struct {
	view         AnchorView
	principals   map[string]*principalEntry
	openSessions int
}

// sessionEntry keeps one bind session and its chain location.
type sessionEntry struct {
	view            SessionView
	originDirectory string
	originDN        string
	currentRevision int
}

// ticketEntry keeps one continuation ticket.
type ticketEntry struct {
	view ContinuationView
}

// ReferralHopBroker follows single-use continuation tickets across anchored
// directories. Every ticket is pinned to the target directory anchor revision
// at mint time, and every session has a fixed hop budget.
type ReferralHopBroker struct {
	cfg                BindLimits
	mu                 sync.Mutex
	seq                uint64
	directories        map[string]*directoryEntry
	sessions           map[string]*sessionEntry
	tickets            map[string]*ticketEntry
	activeSessions     int
	outstandingTickets int
}

// NewReferralHopBroker builds an empty broker with the given limits.
func NewReferralHopBroker(limits BindLimits) *ReferralHopBroker {
	return &ReferralHopBroker{
		cfg:         limits,
		directories: make(map[string]*directoryEntry),
		sessions:    make(map[string]*sessionEntry),
		tickets:     make(map[string]*ticketEntry),
	}
}

func validIdentifier(value string) bool {
	return value != ""
}

func isClosedSession(state string) bool {
	return state == SessionSettled || state == SessionAbandoned
}

func anchorViewLocked(directory *directoryEntry) AnchorView {
	view := directory.view
	view.Principals = len(directory.principals)
	view.Sessions = directory.openSessions
	return view
}

func (b *ReferralHopBroker) nextIDLocked(prefix string) string {
	b.seq++
	return fmt.Sprintf("%s-%012d", prefix, b.seq)
}

// ApplyLimits replaces the limits of the broker when every live count fits.
func (b *ReferralHopBroker) ApplyLimits(limits BindLimits) error {
	if !validBindLimits(limits) {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.directories) > limits.MaxDirectories {
		return ErrLimitsShrink
	}

	maxPrincipals := 0
	for _, directory := range b.directories {
		if count := len(directory.principals); count > maxPrincipals {
			maxPrincipals = count
		}
	}
	if maxPrincipals > limits.MaxPrincipalsPerDirectory {
		return ErrLimitsShrink
	}
	if b.activeSessions > limits.MaxSessions {
		return ErrLimitsShrink
	}
	if b.outstandingTickets > limits.MaxTickets {
		return ErrLimitsShrink
	}

	maxHops := 0
	for _, session := range b.sessions {
		if session.view.Hops > maxHops {
			maxHops = session.view.Hops
		}
	}
	if maxHops > limits.MaxHops {
		return ErrLimitsShrink
	}

	b.cfg = limits
	return nil
}

// Limits returns the limits the broker was built with or last applied.
func (b *ReferralHopBroker) Limits() BindLimits {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cfg
}

// AnchorDirectory registers one directory root at anchor revision one.
func (b *ReferralHopBroker) AnchorDirectory(id string) (AnchorView, error) {
	if !validIdentifier(id) {
		return AnchorView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.directories[id]; exists {
		return AnchorView{}, ErrDirectoryExists
	}
	if len(b.directories) >= b.cfg.MaxDirectories {
		return AnchorView{}, ErrDirectoryCap
	}

	directory := &directoryEntry{
		view: AnchorView{
			ID:       id,
			Revision: 1,
			State:    DirectoryAnchored,
		},
		principals: make(map[string]*principalEntry),
	}
	b.directories[id] = directory
	return anchorViewLocked(directory), nil
}

// RotateAnchor advances the anchor revision of one directory.
func (b *ReferralHopBroker) RotateAnchor(id string) (AnchorView, error) {
	if !validIdentifier(id) {
		return AnchorView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	directory, ok := b.directories[id]
	if !ok {
		return AnchorView{}, ErrDirectoryUnknown
	}
	if directory.view.State == DirectoryRetired {
		return AnchorView{}, ErrDirectoryRetired
	}

	directory.view.Revision++
	return anchorViewLocked(directory), nil
}

// QuarantineDirectory stops new sessions and referral hops into one directory.
func (b *ReferralHopBroker) QuarantineDirectory(id string) (AnchorView, error) {
	if !validIdentifier(id) {
		return AnchorView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	directory, ok := b.directories[id]
	if !ok {
		return AnchorView{}, ErrDirectoryUnknown
	}
	if directory.view.State == DirectoryRetired {
		return AnchorView{}, ErrDirectoryRetired
	}

	directory.view.State = DirectoryQuarantined
	return anchorViewLocked(directory), nil
}

// RestoreDirectory returns one quarantined directory to service.
func (b *ReferralHopBroker) RestoreDirectory(id string) (AnchorView, error) {
	if !validIdentifier(id) {
		return AnchorView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	directory, ok := b.directories[id]
	if !ok {
		return AnchorView{}, ErrDirectoryUnknown
	}
	if directory.view.State == DirectoryRetired {
		return AnchorView{}, ErrDirectoryRetired
	}

	directory.view.State = DirectoryAnchored
	return anchorViewLocked(directory), nil
}

// RetireDirectory retires one directory permanently.
func (b *ReferralHopBroker) RetireDirectory(id string) error {
	if !validIdentifier(id) {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	directory, ok := b.directories[id]
	if !ok {
		return ErrDirectoryUnknown
	}
	directory.view.State = DirectoryRetired
	return nil
}

// AnchorAt returns the public view of one directory anchor.
func (b *ReferralHopBroker) AnchorAt(id string) (AnchorView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	directory, ok := b.directories[id]
	if !ok {
		return AnchorView{}, false
	}
	return anchorViewLocked(directory), true
}

// EnrollPrincipal records one bindable principal under a directory.
func (b *ReferralHopBroker) EnrollPrincipal(directory, dn, secret string) error {
	if !validIdentifier(directory) || !validIdentifier(dn) {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	target, ok := b.directories[directory]
	if !ok {
		return ErrDirectoryUnknown
	}
	if target.view.State == DirectoryRetired {
		return ErrDirectoryRetired
	}
	if _, exists := target.principals[dn]; exists {
		return ErrPrincipalExists
	}
	if len(target.principals) >= b.cfg.MaxPrincipalsPerDirectory {
		return ErrPrincipalCap
	}

	target.principals[dn] = &principalEntry{secret: secret, state: PrincipalEnrolled}
	return nil
}

// LockPrincipal locks one principal against opening new bind sessions.
func (b *ReferralHopBroker) LockPrincipal(directory, dn string) error {
	if !validIdentifier(directory) || !validIdentifier(dn) {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	target, ok := b.directories[directory]
	if !ok {
		return ErrDirectoryUnknown
	}
	if target.view.State == DirectoryRetired {
		return ErrDirectoryRetired
	}
	principal, ok := target.principals[dn]
	if !ok {
		return ErrPrincipalUnknown
	}
	principal.state = PrincipalLocked
	return nil
}

// UnlockPrincipal clears the lock of one principal.
func (b *ReferralHopBroker) UnlockPrincipal(directory, dn string) error {
	if !validIdentifier(directory) || !validIdentifier(dn) {
		return ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	target, ok := b.directories[directory]
	if !ok {
		return ErrDirectoryUnknown
	}
	if target.view.State == DirectoryRetired {
		return ErrDirectoryRetired
	}
	principal, ok := target.principals[dn]
	if !ok {
		return ErrPrincipalUnknown
	}
	principal.state = PrincipalEnrolled
	return nil
}

// PrincipalState reports the state of one principal.
func (b *ReferralHopBroker) PrincipalState(directory, dn string) (string, error) {
	if !validIdentifier(directory) || !validIdentifier(dn) {
		return "", ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	target, ok := b.directories[directory]
	if !ok {
		return "", ErrDirectoryUnknown
	}
	principal, ok := target.principals[dn]
	if !ok {
		return "", ErrPrincipalUnknown
	}
	return principal.state, nil
}

// OpenSession validates one credential and opens a bind session with a fixed
// hop budget.
func (b *ReferralHopBroker) OpenSession(directory, dn, secret string) (SessionView, error) {
	if !validIdentifier(directory) || !validIdentifier(dn) {
		return SessionView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	target, ok := b.directories[directory]
	if !ok {
		return SessionView{}, ErrDirectoryUnknown
	}
	switch target.view.State {
	case DirectoryRetired:
		return SessionView{}, ErrDirectoryRetired
	case DirectoryQuarantined:
		return SessionView{}, ErrDirectoryQuarantined
	}

	principal, ok := target.principals[dn]
	if !ok {
		return SessionView{}, ErrPrincipalUnknown
	}
	if principal.state == PrincipalLocked {
		return SessionView{}, ErrPrincipalLocked
	}
	if subtle.ConstantTimeCompare([]byte(principal.secret), []byte(secret)) != 1 {
		return SessionView{}, ErrCredentialRejected
	}
	if b.activeSessions >= b.cfg.MaxSessions {
		return SessionView{}, ErrSessionCap
	}

	sessionID := b.nextIDLocked("session")
	session := &sessionEntry{
		view: SessionView{
			ID:        sessionID,
			Directory: directory,
			DN:        dn,
			State:     SessionOpen,
			Hops:      0,
			HopBudget: b.cfg.MaxHops,
		},
		originDirectory: directory,
		originDN:        dn,
		currentRevision: target.view.Revision,
	}
	b.sessions[sessionID] = session
	b.activeSessions++
	target.openSessions++
	return session.view, nil
}

// SessionAt returns the public view of one bind session.
func (b *ReferralHopBroker) SessionAt(id string) (SessionView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	session, ok := b.sessions[id]
	if !ok {
		return SessionView{}, false
	}
	return session.view, true
}

// IssueContinuation mints one single-use ticket that carries a session to a
// target directory.
func (b *ReferralHopBroker) IssueContinuation(sessionID, directory, dn string) (ContinuationView, error) {
	if !validIdentifier(sessionID) || !validIdentifier(directory) || !validIdentifier(dn) {
		return ContinuationView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	session, ok := b.sessions[sessionID]
	if !ok {
		return ContinuationView{}, ErrSessionUnknown
	}
	if isClosedSession(session.view.State) {
		return ContinuationView{}, ErrSessionClosed
	}

	target, ok := b.directories[directory]
	if !ok {
		return ContinuationView{}, ErrDirectoryUnknown
	}
	if target.view.State == DirectoryRetired {
		return ContinuationView{}, ErrDirectoryRetired
	}
	if b.outstandingTickets >= b.cfg.MaxTickets {
		return ContinuationView{}, ErrTicketCap
	}

	ticketID := b.nextIDLocked("ticket")
	view := ContinuationView{
		ID:             ticketID,
		Session:        sessionID,
		Directory:      directory,
		DN:             dn,
		State:          ContinuationMinted,
		AnchorRevision: target.view.Revision,
	}
	b.tickets[ticketID] = &ticketEntry{view: view}
	b.outstandingTickets++
	return view, nil
}

// FollowContinuation reconciles ticket, session, principal and target anchor
// in one critical section and commits the single hop only after every check.
func (b *ReferralHopBroker) FollowContinuation(sessionID, ticketID string) (HopView, error) {
	if !validIdentifier(sessionID) || !validIdentifier(ticketID) {
		return HopView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	session, ok := b.sessions[sessionID]
	if !ok {
		return HopView{}, ErrSessionUnknown
	}
	if isClosedSession(session.view.State) {
		return HopView{}, ErrSessionClosed
	}

	ticket, ok := b.tickets[ticketID]
	if !ok || ticket.view.Session != sessionID {
		return HopView{}, ErrTicketUnknown
	}
	if ticket.view.State == ContinuationConsumed {
		return HopView{}, ErrTicketConsumed
	}

	target, ok := b.directories[ticket.view.Directory]
	if !ok {
		return HopView{}, ErrDirectoryUnknown
	}
	switch target.view.State {
	case DirectoryRetired:
		return HopView{}, ErrDirectoryRetired
	case DirectoryQuarantined:
		return HopView{}, ErrDirectoryQuarantined
	}
	if ticket.view.AnchorRevision != target.view.Revision {
		return HopView{}, ErrAnchorStale
	}

	if session.view.Hops >= session.view.HopBudget {
		return HopView{}, ErrHopBudget
	}

	originDirectory, ok := b.directories[session.originDirectory]
	if !ok {
		return HopView{}, ErrDirectoryUnknown
	}
	principal := originDirectory.principals[session.originDN]
	if principal != nil && principal.state == PrincipalLocked {
		return HopView{}, ErrPrincipalLocked
	}

	oldDirectoryID := session.view.Directory
	if oldDirectoryID != ticket.view.Directory {
		if oldDirectory, ok := b.directories[oldDirectoryID]; ok && oldDirectory.openSessions > 0 {
			oldDirectory.openSessions--
		}
		target.openSessions++
	}

	ticket.view.State = ContinuationConsumed
	b.outstandingTickets--

	session.view.Hops++
	session.view.State = SessionFollowing
	session.view.Directory = ticket.view.Directory
	session.view.DN = ticket.view.DN
	session.currentRevision = ticket.view.AnchorRevision

	return HopView{
		Directory: ticket.view.Directory,
		DN:        ticket.view.DN,
		Ordinal:   session.view.Hops,
	}, nil
}

// SettleSession closes one session and reports its resolved directory and DN.
func (b *ReferralHopBroker) SettleSession(sessionID string) (BindOutcome, error) {
	if !validIdentifier(sessionID) {
		return BindOutcome{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	session, ok := b.sessions[sessionID]
	if !ok {
		return BindOutcome{}, ErrSessionUnknown
	}
	if isClosedSession(session.view.State) {
		return BindOutcome{}, ErrSessionClosed
	}

	if current, ok := b.directories[session.view.Directory]; ok && current.openSessions > 0 {
		current.openSessions--
	}
	b.activeSessions--
	session.view.State = SessionSettled

	return BindOutcome{
		Session:   sessionID,
		Directory: session.view.Directory,
		DN:        session.view.DN,
		Hops:      session.view.Hops,
		Revision:  session.currentRevision,
	}, nil
}

// AbandonSession closes one session without a resolution.
func (b *ReferralHopBroker) AbandonSession(sessionID string) (SessionView, error) {
	if !validIdentifier(sessionID) {
		return SessionView{}, ErrInvalidArgument
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	session, ok := b.sessions[sessionID]
	if !ok {
		return SessionView{}, ErrSessionUnknown
	}
	if isClosedSession(session.view.State) {
		return SessionView{}, ErrSessionClosed
	}

	if current, ok := b.directories[session.view.Directory]; ok && current.openSessions > 0 {
		current.openSessions--
	}
	b.activeSessions--
	session.view.State = SessionAbandoned
	return session.view, nil
}

// SessionCount reports the number of sessions still open or following.
func (b *ReferralHopBroker) SessionCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.activeSessions
}

// Sequence reports the next logical sequence number.
func (b *ReferralHopBroker) Sequence() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

// validBindLimits reports whether the limits are usable.
func validBindLimits(limits BindLimits) bool {
	return limits.MaxDirectories > 0 &&
		limits.MaxPrincipalsPerDirectory > 0 &&
		limits.MaxSessions > 0 &&
		limits.MaxHops > 0 &&
		limits.MaxTickets > 0
}

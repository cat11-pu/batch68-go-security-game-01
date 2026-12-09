package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while exchanging user to user credentials.
var (
	ErrInvalidRequest           = errors.New("invalid request")
	ErrServiceExists            = errors.New("service already registered")
	ErrServiceUnknown           = errors.New("service unknown")
	ErrTicketUnknown            = errors.New("ticket unknown")
	ErrTicketExpired            = errors.New("ticket expired")
	ErrAdditionalTicketRequired = errors.New("additional ticket required")
	ErrAdditionalTicketBudget   = errors.New("additional ticket budget exceeded")
	ErrTicketNotServiceTGT      = errors.New("additional ticket is not a service ticket granting ticket")
	ErrRealmMismatch            = errors.New("realm mismatch")
	ErrClockSkew                = errors.New("clock skew exceeded")
	ErrAuthenticatorReplay      = errors.New("authenticator already used")
	ErrSessionKeyMismatch       = errors.New("session key mismatch")
	ErrSessionUnknown           = errors.New("session unknown")
	ErrAlreadyConfirmed         = errors.New("session already confirmed")
	ErrSubKeyMismatch           = errors.New("sub key reply mismatch")
	ErrBadSnapshot              = errors.New("malformed snapshot")
)

const (
	kerberosSnapshotVersion  = 1
	kerberosReplayCacheLimit = 200000
)

// KerberosConfig bounds one user to user exchange.
type KerberosConfig struct {
	ClockSkew            int64
	MaxTicketLife        int64
	ReplayRetention      int64
	MaxAdditionalTickets int
}

// ServiceTGT is the ticket granting ticket a target service holds.
type ServiceTGT struct {
	Service      string
	TicketID     string
	SessionKeyID string
	Realm        string
	IssuedAt     int64
	ExpiresAt    int64
}

// EncodedServiceTicket is the service ticket wrapped with the service own
// ticket granting ticket session key.
type EncodedServiceTicket struct {
	TicketID      string
	Service       string
	Client        string
	SessionKeyID  string
	EncryptedWith string
	IssuedAt      int64
	ExpiresAt     int64
}

// AppRequest is one application request carrying an authenticator.
type AppRequest struct {
	Service         string
	TicketID        string
	AuthenticatorID string
	Client          string
	ClientRealm     string
	SubKey          string
	AuthenticatorAt int64
}

// Session is one established application session.
type Session struct {
	ID              string
	Service         string
	Client          string
	TicketID        string
	EstablishedAt   int64
	SubKeyConfirmed bool
}

// KerberosStats reports user to user exchange counters.
type KerberosStats struct {
	Services      int
	TicketsIssued int
	Sessions      int
	Replays       int
	Rejected      int
	Confirmations int
	Expired       int
}

type replayKey struct {
	Service         string
	AuthenticatorID string
}

type replayEntry struct {
	Service         string `json:"service"`
	AuthenticatorID string `json:"authenticator_id"`
	Client          string `json:"client"`
	TicketID        string `json:"ticket_id"`
	SeenAt          int64  `json:"seen_at"`
	ExpiresAt       int64  `json:"expires_at"`
}

func (e replayEntry) key() replayKey {
	return replayKey{Service: e.Service, AuthenticatorID: e.AuthenticatorID}
}

type sessionState struct {
	Session Session `json:"session"`
	SubKey  string  `json:"sub_key"`
	Reply   string  `json:"reply"`
}

type snapshotFile struct {
	Version      int                             `json:"version"`
	Tick         int64                           `json:"tick"`
	NextSequence uint64                          `json:"next_sequence"`
	Stats        KerberosStats                   `json:"stats"`
	Services     map[string]ServiceTGT           `json:"services"`
	TGTByID      map[string]ServiceTGT           `json:"tgt_by_id"`
	Tickets      map[string]EncodedServiceTicket `json:"tickets"`
	Sessions     []sessionState                  `json:"sessions"`
	Replay       []replayEntry                   `json:"replay"`
}

// KerberosUserToUser owns service ticket granting tickets, encoded service
// tickets, the replay cache and established sessions.
type KerberosUserToUser struct {
	mu           sync.Mutex
	cfg          KerberosConfig
	tick         int64
	nextSequence uint64
	services     map[string]ServiceTGT
	tgtByID      map[string]ServiceTGT
	tickets      map[string]EncodedServiceTicket
	sessions     map[string]*sessionState
	replay       map[replayKey]replayEntry
	replayOrder  []replayKey
	replayHead   int
	stats        KerberosStats
}

// NewKerberosUserToUser builds an empty user to user exchange.
func NewKerberosUserToUser(cfg KerberosConfig) *KerberosUserToUser {
	return &KerberosUserToUser{
		cfg:      cfg,
		services: make(map[string]ServiceTGT),
		tgtByID:  make(map[string]ServiceTGT),
		tickets:  make(map[string]EncodedServiceTicket),
		sessions: make(map[string]*sessionState),
		replay:   make(map[replayKey]replayEntry),
	}
}

// Config returns the exchange configuration.
func (k *KerberosUserToUser) Config() KerberosConfig {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.cfg
}

func validKerberosConfig(cfg KerberosConfig) bool {
	return cfg.ClockSkew > 0 &&
		cfg.MaxTicketLife > 0 &&
		cfg.ReplayRetention > 0 &&
		cfg.MaxAdditionalTickets == 1
}

func withinClockWindow(now, authenticatorAt, skew int64) bool {
	if skew <= 0 {
		return false
	}
	if authenticatorAt >= now {
		return authenticatorAt-now <= skew
	}
	return now-authenticatorAt <= skew
}

func deriveSubKeyReply(sessionID, subKey string) string {
	mac := hmac.New(sha256.New, []byte(subKey))
	mac.Write([]byte("gsb/batch68-go-safety-auth-10/subkey-reply/v1\n"))
	mac.Write([]byte(sessionID))
	return hex.EncodeToString(mac.Sum(nil))
}

// SetTick moves the logical clock forward; backwards moves are rejected.
func (k *KerberosUserToUser) SetTick(tick int64) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if tick < k.tick {
		return ErrInvalidRequest
	}
	k.tick = tick
	k.evictReplayLocked(tick)
	return nil
}

// Tick returns the current logical clock.
func (k *KerberosUserToUser) Tick() int64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.tick
}

// RegisterService registers one target service and the ticket granting ticket
// it holds.
func (k *KerberosUserToUser) RegisterService(service string, tgt ServiceTGT) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !validKerberosConfig(k.cfg) {
		return ErrInvalidRequest
	}
	service = strings.TrimSpace(service)
	if service == "" ||
		tgt.Service != service ||
		tgt.TicketID == "" ||
		tgt.SessionKeyID == "" ||
		tgt.Realm == "" ||
		tgt.ExpiresAt <= tgt.IssuedAt {
		return ErrInvalidRequest
	}
	if _, exists := k.services[service]; exists {
		return ErrServiceExists
	}
	if _, exists := k.tgtByID[tgt.TicketID]; exists {
		return ErrInvalidRequest
	}

	k.services[service] = tgt
	k.tgtByID[tgt.TicketID] = tgt
	k.stats.Services = len(k.services)
	return nil
}

// Service returns the ticket granting ticket of one service.
func (k *KerberosUserToUser) Service(service string) (ServiceTGT, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	tgt, exists := k.services[service]
	if !exists {
		return ServiceTGT{}, ErrServiceUnknown
	}
	return tgt, nil
}

// IssueServiceTicket wraps one service ticket with the service own ticket
// granting ticket session key.
func (k *KerberosUserToUser) IssueServiceTicket(service, client string, additional []string) (EncodedServiceTicket, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	if !validKerberosConfig(k.cfg) {
		return EncodedServiceTicket{}, ErrInvalidRequest
	}
	service = strings.TrimSpace(service)
	if service == "" || client == "" {
		return EncodedServiceTicket{}, ErrInvalidRequest
	}
	tgt, exists := k.services[service]
	if !exists {
		return EncodedServiceTicket{}, ErrServiceUnknown
	}
	if len(additional) == 0 {
		return EncodedServiceTicket{}, ErrAdditionalTicketRequired
	}
	if len(additional) > k.cfg.MaxAdditionalTickets {
		return EncodedServiceTicket{}, ErrAdditionalTicketBudget
	}

	additionalID := additional[0]
	if additionalID == "" {
		return EncodedServiceTicket{}, ErrTicketUnknown
	}
	additionalTGT, exists := k.tgtByID[additionalID]
	if !exists {
		return EncodedServiceTicket{}, ErrTicketUnknown
	}
	if additionalTGT.Service != service || additionalTGT.TicketID != tgt.TicketID {
		return EncodedServiceTicket{}, ErrTicketNotServiceTGT
	}

	now := k.tick
	if now > tgt.ExpiresAt {
		k.stats.Expired++
		return EncodedServiceTicket{}, ErrTicketExpired
	}
	remainingLife := tgt.ExpiresAt - now
	ticketLife := k.cfg.MaxTicketLife
	if remainingLife < ticketLife {
		ticketLife = remainingLife
	}

	k.nextSequence++
	ticketID := "service-ticket-" + strconv.FormatUint(k.nextSequence, 10)
	ticket := EncodedServiceTicket{
		TicketID:      ticketID,
		Service:       service,
		Client:        client,
		SessionKeyID:  tgt.SessionKeyID,
		EncryptedWith: tgt.SessionKeyID,
		IssuedAt:      now,
		ExpiresAt:     now + ticketLife,
	}
	k.tickets[ticketID] = ticket
	k.stats.TicketsIssued++
	return ticket, nil
}

// SubmitAppRequest verifies one application request and establishes a session.
func (k *KerberosUserToUser) SubmitAppRequest(req AppRequest) (result Session, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	defer func() {
		if err != nil {
			k.stats.Rejected++
		}
	}()

	if !validKerberosConfig(k.cfg) {
		return Session{}, ErrInvalidRequest
	}
	if req.Service == "" || req.TicketID == "" || req.AuthenticatorID == "" ||
		req.Client == "" || req.ClientRealm == "" || req.SubKey == "" {
		return Session{}, ErrInvalidRequest
	}

	ticket, exists := k.tickets[req.TicketID]
	if !exists {
		return Session{}, ErrTicketUnknown
	}
	if ticket.Service != req.Service {
		return Session{}, ErrInvalidRequest
	}
	tgt, exists := k.services[req.Service]
	if !exists {
		return Session{}, ErrServiceUnknown
	}
	if req.Client != ticket.Client {
		return Session{}, ErrInvalidRequest
	}
	if ticket.SessionKeyID != tgt.SessionKeyID || ticket.EncryptedWith != tgt.SessionKeyID {
		return Session{}, ErrSessionKeyMismatch
	}
	if req.ClientRealm != tgt.Realm {
		return Session{}, ErrRealmMismatch
	}
	if k.tick > ticket.ExpiresAt {
		k.stats.Expired++
		return Session{}, ErrTicketExpired
	}
	if !withinClockWindow(k.tick, req.AuthenticatorAt, k.cfg.ClockSkew) {
		return Session{}, ErrClockSkew
	}

	k.evictReplayLocked(k.tick)
	replayIdentity := replayKey{Service: req.Service, AuthenticatorID: req.AuthenticatorID}
	if _, exists := k.replay[replayIdentity]; exists {
		k.stats.Replays++
		return Session{}, ErrAuthenticatorReplay
	}
	if len(k.replay) >= kerberosReplayCacheLimit {
		k.evictOldestReplayLocked()
		k.evictReplayLocked(k.tick)
	}

	entry := replayEntry{
		Service:         req.Service,
		AuthenticatorID: req.AuthenticatorID,
		Client:          req.Client,
		TicketID:        req.TicketID,
		SeenAt:          k.tick,
		ExpiresAt:       k.tick + k.cfg.ReplayRetention,
	}
	k.replay[replayIdentity] = entry
	k.replayOrder = append(k.replayOrder, replayIdentity)

	k.nextSequence++
	sessionID := "session-" + strconv.FormatUint(k.nextSequence, 10)
	session := Session{
		ID:            sessionID,
		Service:       req.Service,
		Client:        req.Client,
		TicketID:      req.TicketID,
		EstablishedAt: k.tick,
	}
	k.sessions[sessionID] = &sessionState{
		Session: session,
		SubKey:  req.SubKey,
		Reply:   deriveSubKeyReply(sessionID, req.SubKey),
	}
	k.stats.Sessions++
	return session, nil
}

// SubKeyReply returns the sub key encrypted reply the service must send back.
func (k *KerberosUserToUser) SubKeyReply(sessionID string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	state, exists := k.sessions[sessionID]
	if !exists {
		return "", ErrSessionUnknown
	}
	return state.Reply, nil
}

// ConfirmSubKey completes mutual authentication with the service reply.
func (k *KerberosUserToUser) ConfirmSubKey(sessionID, ack string) (Session, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	state, exists := k.sessions[sessionID]
	if !exists {
		return Session{}, ErrSessionUnknown
	}
	if state.Session.SubKeyConfirmed {
		return state.Session, ErrAlreadyConfirmed
	}
	expected := deriveSubKeyReply(sessionID, state.SubKey)
	if ack == "" || !hmac.Equal([]byte(ack), []byte(expected)) {
		k.stats.Rejected++
		return Session{}, ErrSubKeyMismatch
	}

	state.Session.SubKeyConfirmed = true
	k.stats.Confirmations++
	return state.Session, nil
}

// Session returns one established session.
func (k *KerberosUserToUser) Session(id string) (Session, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	state, exists := k.sessions[id]
	if !exists {
		return Session{}, ErrSessionUnknown
	}
	return state.Session, nil
}

// ReplayCacheSize returns the number of authenticators held by the replay
// cache.
func (k *KerberosUserToUser) ReplayCacheSize() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.evictReplayLocked(k.tick)
	return len(k.replay)
}

// Stats reports user to user exchange counters.
func (k *KerberosUserToUser) Stats() KerberosStats {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.stats
}

func (k *KerberosUserToUser) evictReplayLocked(now int64) {
	for k.replayHead < len(k.replayOrder) {
		key := k.replayOrder[k.replayHead]
		entry, exists := k.replay[key]
		if !exists {
			k.replayHead++
			continue
		}
		if entry.ExpiresAt >= now {
			break
		}
		delete(k.replay, key)
		k.replayHead++
	}
	if k.replayHead >= 1024 && k.replayHead*2 >= len(k.replayOrder) {
		k.replayOrder = append([]replayKey(nil), k.replayOrder[k.replayHead:]...)
		k.replayHead = 0
	}
}

func (k *KerberosUserToUser) evictOldestReplayLocked() {
	for k.replayHead < len(k.replayOrder) {
		key := k.replayOrder[k.replayHead]
		if _, exists := k.replay[key]; exists {
			delete(k.replay, key)
			k.replayHead++
			return
		}
		k.replayHead++
	}
}

// Snapshot exports services, tickets, sessions, the replay cache and counters.
func (k *KerberosUserToUser) Snapshot() ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.evictReplayLocked(k.tick)

	sessions := make([]sessionState, 0, len(k.sessions))
	for _, state := range k.sessions {
		sessions = append(sessions, *state)
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].Session.ID < sessions[j].Session.ID
	})

	replay := make([]replayEntry, 0, len(k.replay))
	for _, key := range k.replayOrder {
		if entry, exists := k.replay[key]; exists {
			replay = append(replay, entry)
		}
	}

	snapshot := snapshotFile{
		Version:      kerberosSnapshotVersion,
		Tick:         k.tick,
		NextSequence: k.nextSequence,
		Stats:        k.stats,
		Services:     k.services,
		TGTByID:      k.tgtByID,
		Tickets:      k.tickets,
		Sessions:     sessions,
		Replay:       replay,
	}
	return json.MarshalIndent(snapshot, "", "  ")
}

// Restore replaces the whole exchange state from a snapshot.
func (k *KerberosUserToUser) Restore(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil || !validSnapshot(&snapshot) {
		return ErrBadSnapshot
	}

	sessions := make(map[string]*sessionState, len(snapshot.Sessions))
	for i := range snapshot.Sessions {
		state := snapshot.Sessions[i]
		sessions[state.Session.ID] = &state
	}
	replay := make(map[replayKey]replayEntry, len(snapshot.Replay))
	replayOrder := make([]replayKey, 0, len(snapshot.Replay))
	for _, entry := range snapshot.Replay {
		key := entry.key()
		replay[key] = entry
		replayOrder = append(replayOrder, key)
	}
	services := snapshot.Services
	if services == nil {
		services = make(map[string]ServiceTGT)
	}
	tgtByID := snapshot.TGTByID
	if tgtByID == nil {
		tgtByID = make(map[string]ServiceTGT)
	}
	tickets := snapshot.Tickets
	if tickets == nil {
		tickets = make(map[string]EncodedServiceTicket)
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	k.tick = snapshot.Tick
	k.nextSequence = snapshot.NextSequence
	k.stats = snapshot.Stats
	k.services = services
	k.tgtByID = tgtByID
	k.tickets = tickets
	k.sessions = sessions
	k.replay = replay
	k.replayOrder = replayOrder
	k.replayHead = 0
	return nil
}

func nonNegativeStats(stats KerberosStats) bool {
	return stats.Services >= 0 &&
		stats.TicketsIssued >= 0 &&
		stats.Sessions >= 0 &&
		stats.Replays >= 0 &&
		stats.Rejected >= 0 &&
		stats.Confirmations >= 0 &&
		stats.Expired >= 0
}

func validSnapshot(snapshot *snapshotFile) bool {
	if snapshot.Version != kerberosSnapshotVersion || snapshot.Tick < 0 || !nonNegativeStats(snapshot.Stats) {
		return false
	}
	if snapshot.Stats.Services != len(snapshot.Services) ||
		snapshot.Stats.TicketsIssued != len(snapshot.Tickets) ||
		snapshot.Stats.Sessions != len(snapshot.Sessions) {
		return false
	}

	for serviceName, tgt := range snapshot.Services {
		if serviceName == "" || tgt.Service != serviceName || tgt.TicketID == "" ||
			tgt.SessionKeyID == "" || tgt.Realm == "" || tgt.ExpiresAt <= tgt.IssuedAt {
			return false
		}
		if indexed, exists := snapshot.TGTByID[tgt.TicketID]; !exists || indexed != tgt {
			return false
		}
	}
	for ticketID, tgt := range snapshot.TGTByID {
		service, exists := snapshot.Services[tgt.Service]
		if ticketID == "" || ticketID != tgt.TicketID || !exists || service != tgt {
			return false
		}
	}

	for ticketID, ticket := range snapshot.Tickets {
		serviceTGT, exists := snapshot.Services[ticket.Service]
		if ticketID == "" || ticketID != ticket.TicketID || ticket.Service == "" ||
			ticket.Client == "" || ticket.SessionKeyID == "" || ticket.EncryptedWith == "" ||
			ticket.ExpiresAt <= ticket.IssuedAt || !exists {
			return false
		}
		if ticket.SessionKeyID != serviceTGT.SessionKeyID || ticket.EncryptedWith != serviceTGT.SessionKeyID {
			return false
		}
	}

	confirmedSessions := 0
	seenSessions := make(map[string]struct{}, len(snapshot.Sessions))
	for _, state := range snapshot.Sessions {
		session := state.Session
		if session.ID == "" {
			return false
		}
		if _, duplicate := seenSessions[session.ID]; duplicate {
			return false
		}
		seenSessions[session.ID] = struct{}{}
		if state.SubKey == "" || state.Reply == "" ||
			state.Reply != deriveSubKeyReply(session.ID, state.SubKey) {
			return false
		}
		ticket, exists := snapshot.Tickets[session.TicketID]
		if !exists || ticket.Service != session.Service || ticket.Client != session.Client {
			return false
		}
		if _, exists := snapshot.Services[session.Service]; !exists {
			return false
		}
		if session.SubKeyConfirmed {
			confirmedSessions++
		}
	}
	if snapshot.Stats.Confirmations != confirmedSessions {
		return false
	}

	seenReplay := make(map[replayKey]struct{}, len(snapshot.Replay))
	for _, entry := range snapshot.Replay {
		key := entry.key()
		if entry.Service == "" || entry.AuthenticatorID == "" || entry.ExpiresAt < entry.SeenAt {
			return false
		}
		if _, duplicate := seenReplay[key]; duplicate {
			return false
		}
		seenReplay[key] = struct{}{}
		if _, exists := snapshot.Services[entry.Service]; !exists {
			return false
		}
		if entry.TicketID != "" {
			if _, exists := snapshot.Tickets[entry.TicketID]; !exists {
				return false
			}
		}
	}
	return true
}

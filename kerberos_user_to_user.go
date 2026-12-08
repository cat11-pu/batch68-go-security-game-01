package task

import "errors"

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

// KerberosUserToUser owns service ticket granting tickets, encoded service
// tickets, the replay cache and established sessions.
type KerberosUserToUser struct {
	cfg KerberosConfig
}

// NewKerberosUserToUser builds an empty user to user exchange.
func NewKerberosUserToUser(cfg KerberosConfig) *KerberosUserToUser {
	return &KerberosUserToUser{cfg: cfg}
}

// Config returns the exchange configuration.
func (k *KerberosUserToUser) Config() KerberosConfig {
	return k.cfg
}

// SetTick moves the logical clock forward; backwards moves are rejected.
func (k *KerberosUserToUser) SetTick(tick int64) error {
	return errNotImplemented
}

// Tick returns the current logical clock.
func (k *KerberosUserToUser) Tick() int64 {
	return 0
}

// RegisterService registers one target service and the ticket granting ticket
// it holds.
func (k *KerberosUserToUser) RegisterService(service string, tgt ServiceTGT) error {
	return errNotImplemented
}

// Service returns the ticket granting ticket of one service.
func (k *KerberosUserToUser) Service(service string) (ServiceTGT, error) {
	return ServiceTGT{}, errNotImplemented
}

// IssueServiceTicket wraps one service ticket with the service own ticket
// granting ticket session key.
func (k *KerberosUserToUser) IssueServiceTicket(service, client string, additional []string) (EncodedServiceTicket, error) {
	return EncodedServiceTicket{}, errNotImplemented
}

// SubmitAppRequest verifies one application request and establishes a session.
func (k *KerberosUserToUser) SubmitAppRequest(req AppRequest) (Session, error) {
	return Session{}, errNotImplemented
}

// SubKeyReply returns the sub key encrypted reply the service must send back.
func (k *KerberosUserToUser) SubKeyReply(sessionID string) (string, error) {
	return "", errNotImplemented
}

// ConfirmSubKey completes mutual authentication with the service reply.
func (k *KerberosUserToUser) ConfirmSubKey(sessionID, ack string) (Session, error) {
	return Session{}, errNotImplemented
}

// Session returns one established session.
func (k *KerberosUserToUser) Session(id string) (Session, error) {
	return Session{}, errNotImplemented
}

// ReplayCacheSize returns the number of authenticators held by the replay
// cache.
func (k *KerberosUserToUser) ReplayCacheSize() int {
	return 0
}

// Stats reports user to user exchange counters.
func (k *KerberosUserToUser) Stats() KerberosStats {
	return KerberosStats{}
}

// Snapshot exports services, tickets, sessions, the replay cache and counters.
func (k *KerberosUserToUser) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole exchange state from a snapshot.
func (k *KerberosUserToUser) Restore(data []byte) error {
	return errNotImplemented
}

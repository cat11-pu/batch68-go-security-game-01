package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while handing out a credential under a pre-authorized code.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrConfigExists         = errors.New("credential config already registered")
	ErrConfigUnknown        = errors.New("credential config unknown")
	ErrConfigBudget         = errors.New("credential config budget exhausted")
	ErrOfferUnknown         = errors.New("offer or pre-authorized code unknown")
	ErrOfferBudget          = errors.New("open offer budget exhausted")
	ErrCodeExpired          = errors.New("pre-authorized code expired")
	ErrCodeReused           = errors.New("pre-authorized code already exchanged")
	ErrTxCodeInvalid        = errors.New("transaction code invalid")
	ErrTxBudget             = errors.New("transaction code attempt budget exhausted")
	ErrProofTooLarge        = errors.New("proof exceeds the byte budget")
	ErrProofSignature       = errors.New("proof signature invalid")
	ErrNonceReplay          = errors.New("holder proof nonce already consumed")
	ErrConfigVersionChanged = errors.New("credential config version changed during the transaction")
	ErrStateViolation       = errors.New("offer state does not allow this operation")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

// IssueConfig carries the lifetimes, attempt limits and byte budgets of the
// issuance service.
type IssueConfig struct {
	MaxProofBytes        int
	MaxTxAttempts        int
	CodeLifetime         time.Duration
	TokenLifetime        time.Duration
	MaxCredentialConfigs int
	MaxPinnedVersions    int
}

// CredentialConfig is one registered credential configuration. Version is the
// configuration generation that an offer pins.
type CredentialConfig struct {
	ID              string
	Version         string
	Format          string
	BindingRequired bool
}

// Offer is the pre-authorized invitation handed to the wallet.
type Offer struct {
	OfferID       string
	Issuer        string
	ConfigID      string
	ConfigVersion string
	PreAuthCode   string
	TxCode        string
	ExpiresAt     time.Time
}

// TokenGrant is the result of exchanging a pre-authorized code.
type TokenGrant struct {
	AccessToken string
	Nonce       string
	ExpiresAt   time.Time
}

// Proof is the holder proof of possession. Signature covers the nonce, the
// audience issuer and the pinned credential config identity and version.
type Proof struct {
	Nonce         string
	Audience      string
	ConfigID      string
	ConfigVersion string
	HolderKey     []byte
	Signature     []byte
}

// IssuedCredential is the credential bound to the holder key.
type IssuedCredential struct {
	Serial        string
	Credential    string
	ConfigID      string
	ConfigVersion string
	HolderKey     []byte
	IssuedAt      time.Time
}

// IssueStats reports offer, exchange and issuance counters.
type IssueStats struct {
	Offers      int
	Exchanged   int
	Issued      int
	Rejected    int
	TxFailures  int
	Invalidated int
	Expired     int
}

// Openid4vciPreauthIssue owns the credential configs, the offers, the
// one-time codes and the consumed holder nonces.
type Openid4vciPreauthIssue struct {
	cfg IssueConfig
	now time.Time
	mu  sync.Mutex
}

// NewOpenid4vciPreauthIssue builds an empty issuance service.
func NewOpenid4vciPreauthIssue(cfg IssueConfig) *Openid4vciPreauthIssue {
	return &Openid4vciPreauthIssue{cfg: cfg}
}

// Config returns the limits the service was built with.
func (s *Openid4vciPreauthIssue) Config() IssueConfig {
	return s.cfg
}

// SetNow moves the module clock used for code and token lifetimes.
func (s *Openid4vciPreauthIssue) SetNow(now time.Time) {
	s.now = now
}

// RegisterConfig registers a credential configuration or bumps its version
// when the same identifier is registered with a new version.
func (s *Openid4vciPreauthIssue) RegisterConfig(cfg CredentialConfig) error {
	return errNotImplemented
}

// CreateOffer pins the current credential config version and issues a
// pre-authorized code, optionally protected by a transaction code.
func (s *Openid4vciPreauthIssue) CreateOffer(issuer string, configID string, txCode string) (Offer, error) {
	return Offer{}, errNotImplemented
}

// ExchangePreAuthCode trades the code and the transaction code for an access
// token and a one-time holder nonce.
func (s *Openid4vciPreauthIssue) ExchangePreAuthCode(code string, txCode string) (TokenGrant, error) {
	return TokenGrant{}, errNotImplemented
}

// SignProof returns the holder signature over the canonical form of the proof
// using the holder private key material.
func (s *Openid4vciPreauthIssue) SignProof(proof Proof, holderKey []byte) ([]byte, error) {
	return nil, errNotImplemented
}

// SubmitProof consumes the holder nonce atomically and issues the credential
// under the version pinned by the offer.
func (s *Openid4vciPreauthIssue) SubmitProof(grant TokenGrant, proof Proof) (IssuedCredential, error) {
	return IssuedCredential{}, errNotImplemented
}

// TxAttempts returns how many transaction code attempts were already counted
// against the offer.
func (s *Openid4vciPreauthIssue) TxAttempts(offerID string) (int, error) {
	return 0, errNotImplemented
}

// InvalidateOffer voids one invitation: its code and nonce must not be usable
// afterwards.
func (s *Openid4vciPreauthIssue) InvalidateOffer(offerID string) error {
	return errNotImplemented
}

// Credential returns one issued credential by serial.
func (s *Openid4vciPreauthIssue) Credential(serial string) (IssuedCredential, bool) {
	return IssuedCredential{}, false
}

// Stats reports offer, exchange and issuance counters.
func (s *Openid4vciPreauthIssue) Stats() IssueStats {
	return IssueStats{}
}

// Snapshot exports configs, offers, consumed codes and nonces and issued
// credentials.
func (s *Openid4vciPreauthIssue) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole service state from a snapshot.
func (s *Openid4vciPreauthIssue) Restore(data []byte) error {
	return errNotImplemented
}

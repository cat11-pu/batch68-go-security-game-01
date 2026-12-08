package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while issuing and checking delegated credentials.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrParentUnknown     = errors.New("parent certificate unknown")
	ErrSignatureInvalid  = errors.New("parent signature invalid")
	ErrAlgorithmMismatch = errors.New("algorithm binding mismatch")
	ErrValidityWindow    = errors.New("validity window violated")
	ErrPurposeMismatch   = errors.New("delegation purpose mismatch")
	ErrDelegationChain   = errors.New("delegated identity cannot delegate")
	ErrCredentialMissing = errors.New("delegated credential missing")
	ErrIdentityBound     = errors.New("identity already bound")
	ErrHandshakeFailed   = errors.New("handshake failed")
	ErrBudgetExceeded    = errors.New("budget exceeded")
)

// DelegationPolicy bounds the credential lifetime, the chain depth and the
// credential size.
type DelegationPolicy struct {
	MaxValiditySeconds int64
	MaxChainDepth      int
	MaxCredentialBytes int
}

// ParentCertificate is the certificate that signs delegated credentials.
type ParentCertificate struct {
	Fingerprint        string
	PublicKeyAlgorithm string
	SigningAlgorithms  []string
	KeyAlgorithms      []string
}

// DelegatedCredential is one short-lived credential issued by a parent
// certificate holder.
type DelegatedCredential struct {
	CredentialID               string
	DelegatedPublicKey         string
	PublicKeyAlgorithm         string
	CertificateVerifyAlgorithm string
	Purpose                    string
	NotBefore                  int64
	NotAfter                   int64
	ParentFingerprint          string
	IssuerIdentity             string
	Signature                  []byte
}

// IssueRequest is the input used to issue one delegated credential.
type IssueRequest struct {
	IssuerIdentity             string
	DelegatedPublicKey         string
	PublicKeyAlgorithm         string
	CertificateVerifyAlgorithm string
	Purpose                    string
	NotBefore                  int64
	NotAfter                   int64
	ParentFingerprint          string
}

// DelegationVerify reports the outcome of one verification stage.
type DelegationVerify struct {
	ConnectionID string
	Stage        string
	Verified     bool
	Algorithm    string
	Reason       string
}

// DelegatedIdentity is the identity bound to a connection after a successful
// delegated credential verification.
type DelegatedIdentity struct {
	ConnectionID string
	Subject      string
	Algorithm    string
	BoundAt      int64
	Delegated    bool
}

// DelegationStats reports delegated credential counters.
type DelegationStats struct {
	Parents   int
	Issued    int
	Presented int
	Verified  int
	Failed    int
	Resumed   int
}

// TlsDelegatedCredential issues short-lived delegated credentials, checks their
// parent signature, algorithm binding, validity window and purpose, and binds
// the delegated identity to one connection.
type TlsDelegatedCredential struct {
	policy DelegationPolicy
}

// NewTlsDelegatedCredential builds a delegation checker with the given policy.
func NewTlsDelegatedCredential(policy DelegationPolicy) *TlsDelegatedCredential {
	return &TlsDelegatedCredential{policy: policy}
}

// Policy returns the configured limits.
func (d *TlsDelegatedCredential) Policy() DelegationPolicy {
	return d.policy
}

// RegisterParent registers the certificate allowed to sign delegated
// credentials.
func (d *TlsDelegatedCredential) RegisterParent(parent ParentCertificate) error {
	return errNotImplemented
}

// Parent returns one registered parent certificate.
func (d *TlsDelegatedCredential) Parent(fingerprint string) (ParentCertificate, error) {
	return ParentCertificate{}, errNotImplemented
}

// Issue signs and returns one delegated credential for a registered parent.
func (d *TlsDelegatedCredential) Issue(req IssueRequest) (DelegatedCredential, error) {
	return DelegatedCredential{}, errNotImplemented
}

// Present records the delegated credential offered on one connection.
func (d *TlsDelegatedCredential) Present(connID string, cred DelegatedCredential) (DelegationVerify, error) {
	return DelegationVerify{}, errNotImplemented
}

// Verify checks the presented credential against the parent signature, the
// declared algorithms, the purpose and the validity window.
func (d *TlsDelegatedCredential) Verify(connID, usedAlgorithm string, now int64) (DelegationVerify, error) {
	return DelegationVerify{}, errNotImplemented
}

// BindIdentity binds the verified delegated identity to the connection exactly
// once.
func (d *TlsDelegatedCredential) BindIdentity(connID string, now int64) (DelegatedIdentity, error) {
	return DelegatedIdentity{}, errNotImplemented
}

// Identity returns the delegated identity bound to the connection.
func (d *TlsDelegatedCredential) Identity(connID string) (DelegatedIdentity, error) {
	return DelegatedIdentity{}, errNotImplemented
}

// ResumeSession re-presents and re-verifies a delegated credential on a
// resumed session.
func (d *TlsDelegatedCredential) ResumeSession(connID string, cred DelegatedCredential, usedAlgorithm string, now int64) (DelegationVerify, error) {
	return DelegationVerify{}, errNotImplemented
}

// FailHandshake marks the connection as failed and blocks application data.
func (d *TlsDelegatedCredential) FailHandshake(connID, reason string) error {
	return errNotImplemented
}

// Stats returns the accumulated counters.
func (d *TlsDelegatedCredential) Stats() DelegationStats {
	return DelegationStats{}
}

// CredentialDigest derives the digest signed by the parent certificate.
func CredentialDigest(parentFingerprint string, cred DelegatedCredential) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%s|%s|%s|%s|%d|%d",
		parentFingerprint,
		cred.CredentialID,
		cred.DelegatedPublicKey,
		cred.PublicKeyAlgorithm,
		cred.CertificateVerifyAlgorithm,
		cred.Purpose,
		cred.IssuerIdentity,
		cred.NotBefore,
		cred.NotAfter,
	)
	return hex.EncodeToString(h.Sum(nil))
}

// SignCredential produces the parent signature over one delegated credential.
func SignCredential(parentFingerprint string, cred DelegatedCredential) []byte {
	return []byte(CredentialDigest(parentFingerprint, cred))
}

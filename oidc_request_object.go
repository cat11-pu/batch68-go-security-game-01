package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while handling request objects.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrKeyExists          = errors.New("client key already registered")
	ErrKeyBudget          = errors.New("client key budget exceeded")
	ErrKeyUnknown         = errors.New("client key unknown")
	ErrObjectInvalid      = errors.New("request object malformed")
	ErrObjectTooLarge     = errors.New("request object over budget")
	ErrSignatureInvalid   = errors.New("request object signature invalid")
	ErrIssuerMismatch     = errors.New("issuer mismatch")
	ErrClientMismatch     = errors.New("client mismatch")
	ErrObjectStale        = errors.New("request object outside its lifetime")
	ErrObjectReused       = errors.New("request object identifier reused")
	ErrParamConflict      = errors.New("sensitive parameter conflict")
	ErrParamBudget        = errors.New("parameter budget exceeded")
	ErrFrozenParams       = errors.New("frozen parameters changed")
	ErrReferenceUnknown   = errors.New("reference address unknown")
	ErrReferenceExists    = errors.New("reference address already registered")
	ErrReferenceRedirect  = errors.New("reference address redirects")
	ErrReferenceExpired   = errors.New("reference address stale")
	ErrReferenceUsed      = errors.New("reference address already used")
	ErrFetchBudget        = errors.New("reference fetch budget exceeded")
	ErrTransactionUnknown = errors.New("authorization transaction unknown")
	ErrBadSnapshot        = errors.New("malformed snapshot")
)

// OidcConfig bounds one issuer.
type OidcConfig struct {
	Issuer           string
	MaxObjectBytes   int
	MaxFetchAttempts int
	FetchTimeout     int64
	MaxClientKeys    int
	IdRetention      int64
	MaxParams        int
}

// ClientKey is one registered signing key of a client.
type ClientKey struct {
	ClientID string
	KeyID    string
	Secret   string
}

// RequestObject is the claim set carried inside a signed object.
type RequestObject struct {
	ID        string
	ClientID  string
	Issuer    string
	IssuedAt  int64
	ExpiresAt int64
	Params    map[string]string
	Reference string
}

// SignedObject is one serialized and signed request object.
type SignedObject struct {
	Payload   string
	Signature string
	KeyID     string
}

// ReferenceDoc is one registered request object address.
type ReferenceDoc struct {
	URL       string
	Payload   string
	Signature string
	KeyID     string
	Redirect  string
}

// SubmitRequest is one authorization submission.
type SubmitRequest struct {
	ClientID  string
	Object    string
	Signature string
	KeyID     string
	Reference string
	Query     map[string]string
}

// AuthorizationParams is the frozen parameter set of one transaction.
type AuthorizationParams struct {
	TransactionID string
	ObjectID      string
	ClientID      string
	Values        map[string]string
	FrozenAt      int64
	ObjectDigest  string
}

// OidcStats reports request object counters.
type OidcStats struct {
	Submitted    int
	Rejected     int
	Transactions int
	Fetches      int
	Conflicts    int
	Reused       int
}

// OidcRequestObject owns client keys, request object identifiers and frozen
// authorization transactions.
type OidcRequestObject struct {
	cfg OidcConfig
}

// NewOidcRequestObject builds an empty issuer.
func NewOidcRequestObject(cfg OidcConfig) *OidcRequestObject {
	return &OidcRequestObject{cfg: cfg}
}

// Config returns the issuer configuration.
func (o *OidcRequestObject) Config() OidcConfig {
	return o.cfg
}

// SetTick moves the logical clock forward; backwards moves are rejected.
func (o *OidcRequestObject) SetTick(tick int64) error {
	return errNotImplemented
}

// Tick returns the current logical clock.
func (o *OidcRequestObject) Tick() int64 {
	return 0
}

// RegisterClientKey registers one client signing key.
func (o *OidcRequestObject) RegisterClientKey(key ClientKey) error {
	return errNotImplemented
}

// SignObject serializes and signs one request object for a registered key.
func (o *OidcRequestObject) SignObject(obj RequestObject, keyID string) (SignedObject, error) {
	return SignedObject{}, errNotImplemented
}

// RegisterReference registers one request object address that may be fetched
// by reference.
func (o *OidcRequestObject) RegisterReference(doc ReferenceDoc) error {
	return errNotImplemented
}

// Submit obtains, verifies and merges one authorization request.
func (o *OidcRequestObject) Submit(req SubmitRequest) (AuthorizationParams, error) {
	return AuthorizationParams{}, errNotImplemented
}

// Transaction returns the frozen parameters of one transaction.
func (o *OidcRequestObject) Transaction(id string) (AuthorizationParams, error) {
	return AuthorizationParams{}, errNotImplemented
}

// ValidateTransaction rechecks frozen parameters at token exchange.
func (o *OidcRequestObject) ValidateTransaction(id string, query map[string]string) error {
	return errNotImplemented
}

// Stats reports request object counters.
func (o *OidcRequestObject) Stats() OidcStats {
	return OidcStats{}
}

// Snapshot exports keys, references, used identifiers, transactions and
// counters.
func (o *OidcRequestObject) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole issuer state from a snapshot.
func (o *OidcRequestObject) Restore(data []byte) error {
	return errNotImplemented
}

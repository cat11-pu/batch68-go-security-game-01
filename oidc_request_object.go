package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
)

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

const (
	oidcSnapshotVersion = 1
	maxReferenceSteps   = 2
)

// FetchStep is one resolved reference-fetch hop.
type FetchStep struct {
	Step     int    `json:"step"`
	URL      string `json:"url"`
	Host     string `json:"host"`
	Redirect string `json:"redirect,omitempty"`
}

type referenceState struct {
	Doc          ReferenceDoc `json:"doc"`
	RegisteredAt int64        `json:"registered_at"`
	Used         bool         `json:"used"`
}

type oidcSnapshot struct {
	Version         int                            `json:"version"`
	Tick            int64                          `json:"tick"`
	NextTransaction int64                          `json:"next_transaction"`
	Keys            map[string]ClientKey           `json:"keys"`
	References      map[string]*referenceState     `json:"references"`
	ObjectIDs       map[string]int64               `json:"object_ids"`
	Transactions    map[string]AuthorizationParams `json:"transactions"`
	Stats           OidcStats                      `json:"stats"`
}

// sensitiveAuthorizationParameters are signed claims that must match the
// outside query exactly. Ordinary claims follow the signed-object priority.
var sensitiveAuthorizationParameters = map[string]struct{}{
	"response_type":         {},
	"response_mode":         {},
	"client_id":             {},
	"redirect_uri":          {},
	"redirect_url":          {},
	"redirect":              {},
	"scope":                 {},
	"state":                 {},
	"nonce":                 {},
	"code_challenge":        {},
	"code_challenge_method": {},
	"authorization_code":    {},
	"code":                  {},
	"access_token":          {},
	"id_token":              {},
	"token":                 {},
}

// OidcRequestObject owns client keys, request object identifiers and frozen
// authorization transactions.
type OidcRequestObject struct {
	cfg          OidcConfig
	mu           sync.RWMutex
	tick         int64
	nextTx       int64
	keys         map[string]ClientKey
	references   map[string]*referenceState
	objectIDs    map[string]int64
	transactions map[string]AuthorizationParams
	stats        OidcStats
}

// NewOidcRequestObject builds an empty issuer.
func NewOidcRequestObject(cfg OidcConfig) *OidcRequestObject {
	return &OidcRequestObject{
		cfg:          cfg,
		keys:         make(map[string]ClientKey),
		references:   make(map[string]*referenceState),
		objectIDs:    make(map[string]int64),
		transactions: make(map[string]AuthorizationParams),
	}
}

// Config returns the issuer configuration.
func (o *OidcRequestObject) Config() OidcConfig {
	return o.cfg
}

// SetTick moves the logical clock forward; backwards moves are rejected.
func (o *OidcRequestObject) SetTick(tick int64) error {
	if tick < 0 {
		return ErrInvalidRequest
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if tick < o.tick {
		return ErrInvalidRequest
	}
	o.tick = tick
	return nil
}

// Tick returns the current logical clock.
func (o *OidcRequestObject) Tick() int64 {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.tick
}

// RegisterClientKey registers one client signing key.
func (o *OidcRequestObject) RegisterClientKey(key ClientKey) error {
	if !validOidcConfig(o.cfg) {
		return ErrInvalidRequest
	}
	if isBlank(key.ClientID) || isBlank(key.KeyID) || isBlank(key.Secret) {
		return ErrInvalidRequest
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if _, exists := o.keys[key.KeyID]; exists {
		return ErrKeyExists
	}
	if len(o.keys) >= o.cfg.MaxClientKeys {
		return ErrKeyBudget
	}
	o.keys[key.KeyID] = key
	return nil
}

// SignObject serializes and signs one request object for a registered key.
func (o *OidcRequestObject) SignObject(obj RequestObject, keyID string) (SignedObject, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()

	key, exists := o.keys[keyID]
	if !exists {
		return SignedObject{}, ErrKeyUnknown
	}
	payload, err := json.Marshal(obj)
	if err != nil {
		return SignedObject{}, fmt.Errorf("%w: %v", ErrObjectInvalid, err)
	}
	return SignedObject{
		Payload:   string(payload),
		Signature: signOidcPayload(key.Secret, payload),
		KeyID:     keyID,
	}, nil
}

// RegisterReference registers one request object address that may be fetched
// by reference.
func (o *OidcRequestObject) RegisterReference(doc ReferenceDoc) error {
	if !validOidcConfig(o.cfg) {
		return ErrInvalidRequest
	}
	if isBlank(doc.URL) {
		return ErrInvalidRequest
	}
	if doc.Redirect == "" && (isBlank(doc.Payload) || isBlank(doc.Signature) || isBlank(doc.KeyID)) {
		return ErrInvalidRequest
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	if _, exists := o.references[doc.URL]; exists {
		return ErrReferenceExists
	}
	o.references[doc.URL] = &referenceState{
		Doc:          doc,
		RegisteredAt: o.tick,
	}
	return nil
}

// Submit obtains, verifies and merges one authorization request.
func (o *OidcRequestObject) Submit(req SubmitRequest) (AuthorizationParams, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.stats.Submitted++
	params, _, err := o.submitLocked(req)
	if err != nil {
		o.stats.Rejected++
		if errors.Is(err, ErrParamConflict) {
			o.stats.Conflicts++
		}
		if errors.Is(err, ErrObjectReused) || errors.Is(err, ErrReferenceUsed) {
			o.stats.Reused++
		}
		return AuthorizationParams{}, err
	}

	o.stats.Transactions++
	return params, nil
}

// SubmitWithFetchTrace runs Submit and returns the in-memory fetch hop trace.
// It is intended for deterministic sampling and fetch-count verification.
func (o *OidcRequestObject) SubmitWithFetchTrace(req SubmitRequest) (AuthorizationParams, []FetchStep, error) {
	o.mu.Lock()
	defer o.mu.Unlock()

	o.stats.Submitted++
	params, steps, err := o.submitLocked(req)
	if err != nil {
		o.stats.Rejected++
		if errors.Is(err, ErrParamConflict) {
			o.stats.Conflicts++
		}
		if errors.Is(err, ErrObjectReused) || errors.Is(err, ErrReferenceUsed) {
			o.stats.Reused++
		}
		return AuthorizationParams{}, steps, err
	}

	o.stats.Transactions++
	return params, steps, nil
}

// Transaction returns the frozen parameters of one transaction.
func (o *OidcRequestObject) Transaction(id string) (AuthorizationParams, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()

	params, exists := o.transactions[id]
	if !exists {
		return AuthorizationParams{}, ErrTransactionUnknown
	}
	return cloneAuthorizationParams(params), nil
}

// ValidateTransaction rechecks frozen parameters at token exchange.
func (o *OidcRequestObject) ValidateTransaction(id string, query map[string]string) error {
	o.mu.RLock()
	defer o.mu.RUnlock()

	params, exists := o.transactions[id]
	if !exists {
		return ErrTransactionUnknown
	}
	for key, value := range query {
		frozen, exists := params.Values[key]
		if !exists || frozen != value {
			return ErrFrozenParams
		}
	}
	return nil
}

// Stats reports request object counters.
func (o *OidcRequestObject) Stats() OidcStats {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.stats
}

// Snapshot exports keys, references, used identifiers, transactions and
// counters.
func (o *OidcRequestObject) Snapshot() ([]byte, error) {
	o.mu.RLock()
	defer o.mu.RUnlock()

	snapshot := oidcSnapshot{
		Version:         oidcSnapshotVersion,
		Tick:            o.tick,
		NextTransaction: o.nextTx,
		Keys:            o.keys,
		References:      o.references,
		ObjectIDs:       o.objectIDs,
		Transactions:    o.transactions,
		Stats:           o.stats,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole issuer state from a snapshot.
func (o *OidcRequestObject) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot oidcSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil || snapshot.Version != oidcSnapshotVersion {
		return ErrBadSnapshot
	}

	keys := make(map[string]ClientKey, len(snapshot.Keys))
	for keyID, key := range snapshot.Keys {
		if keyID == "" || key.KeyID != keyID || isBlank(key.ClientID) || isBlank(key.Secret) {
			return ErrBadSnapshot
		}
		keys[keyID] = key
	}

	references := make(map[string]*referenceState, len(snapshot.References))
	for referenceURL, state := range snapshot.References {
		if referenceURL == "" || state == nil || state.Doc.URL != referenceURL {
			return ErrBadSnapshot
		}
		if state.Doc.Redirect == "" && (isBlank(state.Doc.Payload) || isBlank(state.Doc.Signature) || isBlank(state.Doc.KeyID)) {
			return ErrBadSnapshot
		}
		if state.RegisteredAt < 0 {
			return ErrBadSnapshot
		}
		references[referenceURL] = state
	}

	objectIDs := make(map[string]int64, len(snapshot.ObjectIDs))
	for replayKey, seenAt := range snapshot.ObjectIDs {
		if replayKey == "" || seenAt < 0 {
			return ErrBadSnapshot
		}
		objectIDs[replayKey] = seenAt
	}

	transactions := make(map[string]AuthorizationParams, len(snapshot.Transactions))
	for transactionID, params := range snapshot.Transactions {
		if transactionID == "" || params.TransactionID != transactionID || params.ObjectID == "" || params.ClientID == "" {
			return ErrBadSnapshot
		}
		params.Values = cloneStringMap(params.Values)
		transactions[transactionID] = params
	}

	o.mu.Lock()
	defer o.mu.Unlock()
	o.tick = snapshot.Tick
	o.nextTx = snapshot.NextTransaction
	o.keys = keys
	o.references = references
	o.objectIDs = objectIDs
	o.transactions = transactions
	o.stats = snapshot.Stats
	return nil
}

func (o *OidcRequestObject) submitLocked(req SubmitRequest) (AuthorizationParams, []FetchStep, error) {
	if !validOidcConfig(o.cfg) {
		return AuthorizationParams{}, nil, ErrInvalidRequest
	}
	if isBlank(req.ClientID) {
		return AuthorizationParams{}, nil, ErrInvalidRequest
	}

	if req.Reference != "" {
		return o.submitReferenceLocked(req)
	}
	if req.Object == "" || req.Signature == "" || req.KeyID == "" {
		return AuthorizationParams{}, nil, ErrInvalidRequest
	}
	return o.submitInlineLocked(req)
}

func (o *OidcRequestObject) submitInlineLocked(req SubmitRequest) (AuthorizationParams, []FetchStep, error) {
	claim, err := o.evaluateObjectLocked(req.ClientID, req.Object, req.Signature, req.KeyID)
	if err != nil {
		return AuthorizationParams{}, nil, err
	}
	params, err := o.freezeTransactionLocked(req, claim, req.Object)
	if err != nil {
		return AuthorizationParams{}, nil, err
	}
	return params, nil, nil
}

func (o *OidcRequestObject) submitReferenceLocked(req SubmitRequest) (AuthorizationParams, []FetchStep, error) {
	initial, exists := o.references[req.Reference]
	if !exists {
		return AuthorizationParams{}, nil, ErrReferenceUnknown
	}
	if o.referenceExpiredLocked(initial) {
		return AuthorizationParams{}, nil, ErrReferenceExpired
	}
	if initial.Used {
		return AuthorizationParams{}, nil, ErrReferenceUsed
	}

	stepLimit := o.cfg.MaxFetchAttempts
	if stepLimit > maxReferenceSteps {
		stepLimit = maxReferenceSteps
	}
	if stepLimit < 1 {
		return AuthorizationParams{}, nil, ErrInvalidRequest
	}

	steps := make([]FetchStep, 0, stepLimit)
	visited := make(map[string]struct{}, stepLimit)
	currentURL := req.Reference
	current := initial

	for stepNumber := 1; stepNumber <= stepLimit; stepNumber++ {
		if _, repeated := visited[currentURL]; repeated {
			return AuthorizationParams{}, steps, fmt.Errorf("%w: redirect cycle", ErrReferenceRedirect)
		}
		visited[currentURL] = struct{}{}

		o.stats.Fetches++
		step := FetchStep{Step: stepNumber, URL: currentURL, Redirect: current.Doc.Redirect}
		if parsedURL, err := url.Parse(currentURL); err == nil {
			step.Host = parsedURL.Host
		}
		steps = append(steps, step)

		if current.Doc.Redirect == "" {
			break
		}
		if stepNumber == stepLimit {
			if stepLimit >= maxReferenceSteps {
				return AuthorizationParams{}, steps, fmt.Errorf("%w: chain exceeds %d steps", ErrReferenceRedirect, maxReferenceSteps)
			}
			return AuthorizationParams{}, steps, fmt.Errorf("%w: step %d", ErrFetchBudget, stepLimit)
		}

		nextURL := current.Doc.Redirect
		next, exists := o.references[nextURL]
		if !exists {
			return AuthorizationParams{}, steps, fmt.Errorf("%w: %s", ErrReferenceRedirect, nextURL)
		}
		if o.referenceExpiredLocked(next) {
			return AuthorizationParams{}, steps, ErrReferenceExpired
		}
		currentURL = nextURL
		current = next
	}

	finalDoc := current.Doc
	claim, err := o.evaluateObjectLocked(req.ClientID, finalDoc.Payload, finalDoc.Signature, finalDoc.KeyID)
	if err != nil {
		return AuthorizationParams{}, steps, err
	}
	params, err := o.freezeTransactionLocked(req, claim, finalDoc.Payload)
	if err != nil {
		return AuthorizationParams{}, steps, err
	}
	initial.Used = true
	return params, steps, nil
}

func (o *OidcRequestObject) evaluateObjectLocked(clientID, payload, signature, keyID string) (RequestObject, error) {
	if len(payload) > o.cfg.MaxObjectBytes {
		return RequestObject{}, ErrObjectTooLarge
	}

	var claim RequestObject
	if err := json.Unmarshal([]byte(payload), &claim); err != nil {
		return RequestObject{}, fmt.Errorf("%w: %v", ErrObjectInvalid, err)
	}
	if claim.ID == "" || claim.ClientID == "" || claim.Issuer == "" {
		return RequestObject{}, ErrObjectInvalid
	}

	key, exists := o.keys[keyID]
	if !exists {
		return RequestObject{}, ErrKeyUnknown
	}
	if !verifyOidcSignature(key.Secret, payload, signature) {
		return RequestObject{}, ErrSignatureInvalid
	}
	if claim.Issuer != o.cfg.Issuer {
		return RequestObject{}, ErrIssuerMismatch
	}
	if claim.ClientID != clientID {
		return RequestObject{}, ErrClientMismatch
	}
	if o.tick < claim.IssuedAt || o.tick > claim.ExpiresAt {
		return RequestObject{}, ErrObjectStale
	}
	return claim, nil
}

func (o *OidcRequestObject) freezeTransactionLocked(req SubmitRequest, claim RequestObject, payload string) (AuthorizationParams, error) {
	values, err := mergeAuthorizationParams(claim.Params, req.Query, o.cfg.MaxParams)
	if err != nil {
		return AuthorizationParams{}, err
	}

	replayKey := claim.ClientID + "\x00" + claim.ID
	if seenAt, exists := o.objectIDs[replayKey]; exists && o.tick-seenAt <= o.cfg.IdRetention {
		return AuthorizationParams{}, ErrObjectReused
	}

	digest := sha256.Sum256([]byte(payload))
	transactionID := fmt.Sprintf("tx-%d", o.nextTx)
	o.nextTx++

	stored := AuthorizationParams{
		TransactionID: transactionID,
		ObjectID:      claim.ID,
		ClientID:      req.ClientID,
		Values:        values,
		FrozenAt:      o.tick,
		ObjectDigest:  hex.EncodeToString(digest[:]),
	}
	o.transactions[transactionID] = stored
	o.objectIDs[replayKey] = o.tick
	return cloneAuthorizationParams(stored), nil
}

func (o *OidcRequestObject) referenceExpiredLocked(state *referenceState) bool {
	return o.tick-state.RegisteredAt > o.cfg.FetchTimeout
}

func mergeAuthorizationParams(objectParams, query map[string]string, maxParams int) (map[string]string, error) {
	merged := cloneStringMap(objectParams)
	for key, queryValue := range query {
		if key == "" {
			return nil, ErrInvalidRequest
		}
		objectValue, exists := merged[key]
		if !exists {
			merged[key] = queryValue
			continue
		}
		if objectValue == queryValue {
			continue
		}
		if isSensitiveParameter(key) {
			return nil, ErrParamConflict
		}
		// Signed object claims have priority for ordinary parameters.
	}
	if len(merged) > maxParams {
		return nil, ErrParamBudget
	}
	return merged, nil
}

func isSensitiveParameter(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if _, sensitive := sensitiveAuthorizationParameters[lower]; sensitive {
		return true
	}
	return strings.Contains(lower, "redirect") ||
		strings.Contains(lower, "token") ||
		strings.Contains(lower, "nonce") ||
		strings.Contains(lower, "challenge")
}

func validOidcConfig(cfg OidcConfig) bool {
	return !isBlank(cfg.Issuer) &&
		cfg.MaxObjectBytes > 0 &&
		cfg.MaxFetchAttempts > 0 &&
		cfg.FetchTimeout > 0 &&
		cfg.MaxClientKeys > 0 &&
		cfg.IdRetention > 0 &&
		cfg.MaxParams > 0
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cloneStringMap(input map[string]string) map[string]string {
	result := make(map[string]string, len(input))
	for key, value := range input {
		result[key] = value
	}
	return result
}

func cloneAuthorizationParams(params AuthorizationParams) AuthorizationParams {
	params.Values = cloneStringMap(params.Values)
	return params
}

func signOidcPayload(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(payload)
	return hex.EncodeToString(mac.Sum(nil))
}

func verifyOidcSignature(secret, payload, signature string) bool {
	expected := signOidcPayload(secret, []byte(payload))
	return hmac.Equal([]byte(expected), []byte(signature))
}

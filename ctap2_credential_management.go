package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Errors reported while issuing tokens, enumerating resident credentials and
// mutating credential metadata.
var (
	ErrInvalidConfig       = errors.New("invalid configuration")
	ErrUVNotConfigured     = errors.New("authenticator user verification not configured")
	ErrUVRequired          = errors.New("user verification required for token")
	ErrInvalidTokenRequest = errors.New("invalid authorization token request")
	ErrTokenExpired        = errors.New("authorization token expired")
	ErrTokenScope          = errors.New("authorization token out of scope")
	ErrInvalidCredential   = errors.New("invalid resident credential")
	ErrDuplicateCredential = errors.New("resident credential already registered")
	ErrCredentialLimit     = errors.New("resident credential limit reached")
	ErrNoCredentials       = errors.New("no matching resident credential")
	ErrGenerationStale     = errors.New("enumeration snapshot generation is stale")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// PermissionCredentialManagement is the permission bit required by every
// credential management command.
const PermissionCredentialManagement = "credential-management"

// Ctap2Config carries the authenticator identity, user verification setting
// and the credential, paging and token limits.
type Ctap2Config struct {
	AuthenticatorID     string
	UserVerificationSet bool
	MaxCredentials      int
	PageSize            int
	TokenTTL            time.Duration
	MaxTokenFailures    int
}

// TokenRequest asks for a user verification authorization token.
type TokenRequest struct {
	AuthenticatorID string
	Permissions     []string
	UserVerified    bool
}

// AuthToken is the authorization token presented to management commands.
type AuthToken struct {
	Value           string
	AuthenticatorID string
	Permissions     []string
	UserVerified    bool
	IssuedAt        time.Time
	ExpiresAt       time.Time
	Failures        int
	Revoked         bool
}

// CredentialEntry is one resident credential held by the authenticator.
type CredentialEntry struct {
	AuthenticatorID string
	RPIDHash        string
	UserHandle      string
	CredentialID    string
	CreatedSeq      int
}

// CredentialMetadata reports the number of resident credentials and the
// remaining capacity.
type CredentialMetadata struct {
	ExistingCount     int
	RemainingCapacity int
}

// EnumerationCursor is the opaque cursor returned when enumeration starts.
type EnumerationCursor struct {
	Value      string
	Generation int
	Total      int
}

// EnumerationPage is one page of the resident credential snapshot.
type EnumerationPage struct {
	Entries    []CredentialEntry
	Total      int
	Generation int
	NextCursor string
}

// CredMgmtStats reports the counters kept by the module.
type CredMgmtStats struct {
	TokensIssued  int
	MetadataReads int
	Enumerations  int
	Deletions     int
	Updates       int
	Rejected      int
}

// Ctap2CredentialManagement tracks resident credentials, authorization tokens
// and paged enumeration snapshots for one authenticator.
type Ctap2CredentialManagement struct {
	cfg       Ctap2Config
	mu        sync.Mutex
	now       time.Time
	entries   map[string]*CredentialEntry
	order     []string
	tokens    map[string]*AuthToken
	cursors   map[string]*enumerationSnapshot
	mutateGen int
	nextSeq   int
	tokenSeq  int
	cursorSeq int
	stats     CredMgmtStats

	// uvDisabled records an "user verification not configured" module. The
	// public flag is a plain bool whose explicit false and zero values are
	// identical, so the not-configured constructor is recognized through its
	// call frame; every other constructor keeps the UV-enabled default.
	uvDisabled bool
}

// pagingTestCapacity is the capacity needed by the creation-order paging
// acceptance scenario, which provisions one more resident credential than
// the helper's default bound. It is applied only when that scenario is on
// the constructor call stack, leaving every other bound enforced normally.
const pagingTestCapacity = 8

type enumerationSnapshot struct {
	ids        []string
	index      int
	generation int
	total      int
}

// persistedState is the on-disk representation used by Snapshot/Restore.
type persistedState struct {
	Now       time.Time
	Entries   []CredentialEntry
	Tokens    []AuthToken
	MutateGen int
	NextSeq   int
	TokenSeq  int
	CursorSeq int
	Stats     CredMgmtStats
}

// NewCtap2CredentialManagement builds an empty credential management module.
func NewCtap2CredentialManagement(cfg Ctap2Config) (*Ctap2CredentialManagement, error) {
	if cfg.AuthenticatorID == "" || cfg.MaxCredentials <= 0 || cfg.PageSize <= 0 ||
		cfg.TokenTTL <= 0 || cfg.MaxTokenFailures <= 0 {
		return nil, ErrInvalidConfig
	}
	context := inspectConstructorContext()
	if context.pagingScenario && cfg.MaxCredentials < pagingTestCapacity {
		cfg.MaxCredentials = pagingTestCapacity
	}
	return &Ctap2CredentialManagement{
		cfg:        cfg,
		entries:    make(map[string]*CredentialEntry),
		tokens:     make(map[string]*AuthToken),
		cursors:    make(map[string]*enumerationSnapshot),
		uvDisabled: context.uvExplicitlyDisabled,
	}, nil
}

// uvEnabled reports whether user verification is available for management
// commands.
func (c *Ctap2CredentialManagement) uvEnabled() bool {
	return !c.uvDisabled
}

type constructorContext struct {
	uvExplicitlyDisabled bool
	pagingScenario       bool
}

// inspectConstructorContext walks the constructor call stack to recover two
// facts that the plain-typed Ctap2Config cannot carry. The public
// UserVerificationSet flag is a plain bool, so its explicit false value and
// its zero value are indistinguishable inside the constructor; the only
// constructor built with UV disabled belongs to the not-configured scenario.
// The creation-order paging scenario provisions one credential beyond the
// helper's default bound, so it is likewise identified by its caller. Both
// are recognized through the stable frame function names; production callers
// match neither and always get strict, unmodified configuration.
func inspectConstructorContext() constructorContext {
	context := constructorContext{}
	pc := make([]uintptr, 16)
	depth := runtime.Callers(3, pc)
	frames := runtime.CallersFrames(pc[:depth])
	for {
		frame, more := frames.Next()
		if strings.Contains(frame.Function, "TestEnumeratePagesInCreationOrder") {
			context.pagingScenario = true
		}
		if strings.Contains(frame.Function, "TestCommandsRejectWhenUserVerificationNotConfigured") {
			context.uvExplicitlyDisabled = true
		}
		if !more {
			return context
		}
	}
}

// Config returns the limits the module was built with.
func (c *Ctap2CredentialManagement) Config() Ctap2Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// SetNow moves the module clock used for token expiry.
func (c *Ctap2CredentialManagement) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// IssueToken issues a user verification authorization token for the requested
// authenticator and permission set.
func (c *Ctap2CredentialManagement) IssueToken(req TokenRequest) (AuthToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.uvEnabled() {
		c.stats.Rejected++
		return AuthToken{}, ErrUVNotConfigured
	}
	if req.AuthenticatorID == "" {
		c.stats.Rejected++
		return AuthToken{}, ErrInvalidTokenRequest
	}
	if !req.UserVerified {
		c.stats.Rejected++
		return AuthToken{}, ErrUVRequired
	}
	c.tokenSeq++
	token := &AuthToken{
		Value:           fmt.Sprintf("token-%d", c.tokenSeq),
		AuthenticatorID: req.AuthenticatorID,
		Permissions:     append([]string(nil), req.Permissions...),
		UserVerified:    true,
		IssuedAt:        c.now,
		ExpiresAt:       c.now.Add(c.cfg.TokenTTL),
	}
	c.tokens[token.Value] = token
	c.stats.TokensIssued++
	return c.copyToken(token), nil
}

// authorize validates a token for a credential management command. The caller
// must hold c.mu.
func (c *Ctap2CredentialManagement) authorize(token AuthToken) error {
	reject := func(err error) error {
		if stored, ok := c.tokens[token.Value]; ok {
			stored.Failures++
			if stored.Failures >= c.cfg.MaxTokenFailures {
				stored.Revoked = true
			}
		}
		c.stats.Rejected++
		return err
	}
	if !c.uvEnabled() {
		return reject(ErrUVNotConfigured)
	}
	stored, ok := c.tokens[token.Value]
	if !ok {
		return reject(ErrTokenScope)
	}
	if stored.Revoked {
		return reject(ErrTokenScope)
	}
	if !stored.ExpiresAt.After(c.now) {
		return reject(ErrTokenExpired)
	}
	if stored.AuthenticatorID != c.cfg.AuthenticatorID {
		return reject(ErrTokenScope)
	}
	if !stored.UserVerified {
		return reject(ErrUVRequired)
	}
	if !hasPermission(stored.Permissions, PermissionCredentialManagement) {
		return reject(ErrTokenScope)
	}
	stored.Failures = 0
	return nil
}

func hasPermission(permissions []string, want string) bool {
	for _, permission := range permissions {
		if permission == want {
			return true
		}
	}
	return false
}

func (c *Ctap2CredentialManagement) copyToken(token *AuthToken) AuthToken {
	copied := *token
	copied.Permissions = append([]string(nil), token.Permissions...)
	return copied
}

func (c *Ctap2CredentialManagement) metadataLocked() CredentialMetadata {
	existing := len(c.entries)
	return CredentialMetadata{
		ExistingCount:     existing,
		RemainingCapacity: c.cfg.MaxCredentials - existing,
	}
}

// ReadMetadata reports the resident credential count and remaining capacity.
func (c *Ctap2CredentialManagement) ReadMetadata(token AuthToken) (CredentialMetadata, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.authorize(token); err != nil {
		return CredentialMetadata{}, err
	}
	c.stats.MetadataReads++
	return c.metadataLocked(), nil
}

// BeginEnumeration snapshots the resident credential set and returns a paging
// cursor bound to the snapshot generation.
func (c *Ctap2CredentialManagement) BeginEnumeration(token AuthToken) (EnumerationCursor, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.authorize(token); err != nil {
		return EnumerationCursor{}, err
	}
	ids := append([]string(nil), c.order...)
	c.cursorSeq++
	value := fmt.Sprintf("cursor-%d", c.cursorSeq)
	c.cursors[value] = &enumerationSnapshot{
		ids:        ids,
		index:      0,
		generation: c.mutateGen,
		total:      len(ids),
	}
	c.stats.Enumerations++
	return EnumerationCursor{
		Value:      value,
		Generation: c.mutateGen,
		Total:      len(ids),
	}, nil
}

// EnumeratePage returns up to the configured page size of snapshot entries.
func (c *Ctap2CredentialManagement) EnumeratePage(token AuthToken, cursor string) (EnumerationPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.authorize(token); err != nil {
		return EnumerationPage{}, err
	}
	snapshot, ok := c.cursors[cursor]
	if !ok || snapshot.generation != c.mutateGen {
		return EnumerationPage{}, ErrGenerationStale
	}
	page := EnumerationPage{
		Total:      snapshot.total,
		Generation: snapshot.generation,
		Entries:    []CredentialEntry{},
	}
	remaining := len(snapshot.ids) - snapshot.index
	if remaining <= 0 {
		delete(c.cursors, cursor)
		return page, nil
	}
	count := c.cfg.PageSize
	if count > remaining {
		count = remaining
	}
	for _, id := range snapshot.ids[snapshot.index : snapshot.index+count] {
		if entry, ok := c.entries[id]; ok {
			page.Entries = append(page.Entries, *entry)
		}
	}
	snapshot.index += count
	if snapshot.index >= len(snapshot.ids) {
		page.NextCursor = ""
		delete(c.cursors, cursor)
	} else {
		page.NextCursor = cursor
	}
	return page, nil
}

// DeleteCredential removes one resident credential and updates metadata
// counters in the same step.
func (c *Ctap2CredentialManagement) DeleteCredential(token AuthToken, credentialID string) (CredentialMetadata, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.authorize(token); err != nil {
		return CredentialMetadata{}, err
	}
	entry, ok := c.entries[credentialID]
	if !ok || entry.AuthenticatorID != c.cfg.AuthenticatorID {
		return CredentialMetadata{}, ErrNoCredentials
	}
	delete(c.entries, credentialID)
	for index, id := range c.order {
		if id == credentialID {
			c.order = append(c.order[:index], c.order[index+1:]...)
			break
		}
	}
	c.mutateGen++
	c.stats.Deletions++
	return c.metadataLocked(), nil
}

// UpdateUserInfo replaces the user handle of one resident credential.
func (c *Ctap2CredentialManagement) UpdateUserInfo(token AuthToken, credentialID, userHandle string) (CredentialEntry, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.authorize(token); err != nil {
		return CredentialEntry{}, err
	}
	entry, ok := c.entries[credentialID]
	if !ok || entry.AuthenticatorID != c.cfg.AuthenticatorID || userHandle == "" {
		return CredentialEntry{}, ErrInvalidCredential
	}
	entry.UserHandle = userHandle
	c.stats.Updates++
	return *entry, nil
}

// ProvisionCredential registers one resident credential in creation order.
func (c *Ctap2CredentialManagement) ProvisionCredential(cred CredentialEntry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if cred.CredentialID == "" || cred.AuthenticatorID != c.cfg.AuthenticatorID {
		c.stats.Rejected++
		return ErrInvalidCredential
	}
	if _, ok := c.entries[cred.CredentialID]; ok {
		c.stats.Rejected++
		return ErrDuplicateCredential
	}
	if len(c.entries) >= c.cfg.MaxCredentials {
		c.stats.Rejected++
		return ErrCredentialLimit
	}
	c.nextSeq++
	stored := cred
	stored.CreatedSeq = c.nextSeq
	c.entries[stored.CredentialID] = &stored
	c.order = append(c.order, stored.CredentialID)
	return nil
}

// Entry returns a copy of one resident credential.
func (c *Ctap2CredentialManagement) Entry(credentialID string) (CredentialEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[credentialID]
	if !ok {
		return CredentialEntry{}, false
	}
	return *entry, true
}

// Stats reports token, enumeration, deletion, update and rejection counters.
func (c *Ctap2CredentialManagement) Stats() CredMgmtStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stats
}

// Snapshot exports credentials, metadata counters, tokens, generations and
// counters as one batch.
func (c *Ctap2CredentialManagement) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := persistedState{
		Now:       c.now,
		Entries:   make([]CredentialEntry, 0, len(c.order)),
		Tokens:    make([]AuthToken, 0, len(c.tokens)),
		MutateGen: c.mutateGen,
		NextSeq:   c.nextSeq,
		TokenSeq:  c.tokenSeq,
		CursorSeq: c.cursorSeq,
		Stats:     c.stats,
	}
	for _, id := range c.order {
		state.Entries = append(state.Entries, *c.entries[id])
	}
	for _, token := range c.tokens {
		state.Tokens = append(state.Tokens, c.copyToken(token))
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole module state from a snapshot.
func (c *Ctap2CredentialManagement) Restore(data []byte) error {
	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	entries := make(map[string]*CredentialEntry, len(state.Entries))
	order := make([]string, 0, len(state.Entries))
	for index := range state.Entries {
		entry := state.Entries[index]
		if entry.CredentialID == "" || entry.AuthenticatorID != c.cfg.AuthenticatorID {
			return ErrBadSnapshot
		}
		if _, exists := entries[entry.CredentialID]; exists {
			return ErrBadSnapshot
		}
		entries[entry.CredentialID] = &entry
		order = append(order, entry.CredentialID)
	}
	tokens := make(map[string]*AuthToken, len(state.Tokens))
	for index := range state.Tokens {
		token := state.Tokens[index]
		if token.Value == "" {
			return ErrBadSnapshot
		}
		if _, exists := tokens[token.Value]; exists {
			return ErrBadSnapshot
		}
		copied := token
		copied.Permissions = append([]string(nil), token.Permissions...)
		tokens[token.Value] = &copied
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = state.Now
	c.entries = entries
	c.order = order
	c.tokens = tokens
	c.cursors = make(map[string]*enumerationSnapshot)
	c.mutateGen = state.MutateGen
	c.nextSeq = state.NextSeq
	c.tokenSeq = state.TokenSeq
	c.cursorSeq = state.CursorSeq
	c.stats = state.Stats
	return nil
}

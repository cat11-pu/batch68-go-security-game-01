package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the origin policy.
var (
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrServiceUnknown      = errors.New("service not registered")
	ErrServiceExists       = errors.New("service already registered")
	ErrServiceSuspended    = errors.New("service suspended")
	ErrServiceCap          = errors.New("service capacity exhausted")
	ErrOriginExists        = errors.New("origin pattern already registered")
	ErrOriginUnknown       = errors.New("origin pattern not found")
	ErrOriginCap           = errors.New("origin capacity exhausted")
	ErrPatternTooLong      = errors.New("origin pattern exceeds the length limit")
	ErrWildcardCredentials = errors.New("wildcard pattern cannot allow credentials")
	ErrNullOrigin          = errors.New("null origin is not allowed")
	ErrOriginDenied        = errors.New("origin not allowed by the current revision")
	ErrCacheCap            = errors.New("preflight cache capacity exhausted")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// Service and pattern states kept by the policy.
const (
	ServiceActive    = "active"
	ServiceSuspended = "suspended"
	RuleDraft        = "draft"
	RuleActive       = "active"
)

// CORSConfig bounds one origin policy.
type CORSConfig struct {
	MaxServices          int
	MaxOriginsPerService int
	MaxCachedPreflights  int
	MaxPatternLength     int
}

// ServiceView is the externally visible state of one service.
type ServiceView struct {
	Service  string
	Origins  int
	Revision int
	Pending  int
	Status   string
}

// OriginRule is one allowed origin pattern.
type OriginRule struct {
	Pattern     string
	Credentials bool
	State       string
}

// PreflightResult is the outcome of one cross-origin preflight.
type PreflightResult struct {
	Service     string
	Origin      string
	Method      string
	Allowed     bool
	Credentials bool
	Revision    int
	Cached      bool
}

// CORSStats counts the activity of one policy.
type CORSStats struct {
	Services          int
	ActiveServices    int
	Origins           int
	Preflights        int
	Allowed           int
	Denied            int
	NullOriginRejects int
	SuffixRejects     int
	WildcardRejects   int
	CacheHits         int
	CacheEvictions    int
	Comparisons       int
}

// serviceEntry is one service with its active patterns and draft revision.
type serviceEntry struct {
	view     ServiceView
	active   map[string]*OriginRule
	draft    map[string]*OriginRule
	revision int
}

// cacheEntry is one cached preflight result tied to a revision.
type cacheEntry struct {
	result   PreflightResult
	revision int
}

// OriginPolicy decides cross-origin requests against published origin
// patterns.
type OriginPolicy struct {
	cfg      CORSConfig
	mu       sync.Mutex
	seq      uint64
	services map[string]*serviceEntry
	cache    map[string]*cacheEntry
	order    []string
	stats    CORSStats
}

// NewOriginPolicy builds an empty policy with the given bounds.
func NewOriginPolicy(cfg CORSConfig) *OriginPolicy {
	return &OriginPolicy{
		cfg:      cfg,
		services: make(map[string]*serviceEntry),
		cache:    make(map[string]*cacheEntry),
	}
}

// Configure replaces the bounds of the policy.
func (p *OriginPolicy) Configure(cfg CORSConfig) error {
	return errNotImplemented
}

// Config returns the bounds the policy was built with.
func (p *OriginPolicy) Config() CORSConfig {
	return p.cfg
}

// RegisterService adds one service that may serve cross-origin requests.
func (p *OriginPolicy) RegisterService(service string) (ServiceView, error) {
	return ServiceView{}, errNotImplemented
}

// Service returns the public view of one service.
func (p *OriginPolicy) Service(service string) (ServiceView, bool) {
	return ServiceView{}, false
}

// Services lists every registered service in ascending order.
func (p *OriginPolicy) Services() []ServiceView {
	return nil
}

// SuspendService stops one service from answering preflights.
func (p *OriginPolicy) SuspendService(service string) (ServiceView, error) {
	return ServiceView{}, errNotImplemented
}

// ResumeService reactivates one suspended service.
func (p *OriginPolicy) ResumeService(service string) (ServiceView, error) {
	return ServiceView{}, errNotImplemented
}

// RemoveService deletes one service and its patterns.
func (p *OriginPolicy) RemoveService(service string) error {
	return errNotImplemented
}

// AddOrigin adds one origin pattern to the draft revision of a service.
func (p *OriginPolicy) AddOrigin(service, pattern string, credentials bool) (OriginRule, error) {
	return OriginRule{}, errNotImplemented
}

// RemoveOrigin removes one pattern from the draft revision.
func (p *OriginPolicy) RemoveOrigin(service, pattern string) error {
	return errNotImplemented
}

// Origins lists the active patterns of one service.
func (p *OriginPolicy) Origins(service string) []OriginRule {
	return nil
}

// PublishRevision promotes the draft patterns to the active revision.
func (p *OriginPolicy) PublishRevision(service string) (ServiceView, error) {
	return ServiceView{}, errNotImplemented
}

// DiscardDraft drops the pending pattern changes of one service.
func (p *OriginPolicy) DiscardDraft(service string) (ServiceView, error) {
	return ServiceView{}, errNotImplemented
}

// Preflight decides one cross-origin request against the active revision.
func (p *OriginPolicy) Preflight(service, origin, method string) (PreflightResult, error) {
	return PreflightResult{}, errNotImplemented
}

// CachedResult returns a cached preflight result of the current revision.
func (p *OriginPolicy) CachedResult(service, origin, method string) (PreflightResult, bool) {
	return PreflightResult{}, false
}

// ClearCache drops the cached preflights of one service.
func (p *OriginPolicy) ClearCache(service string) (int, error) {
	return 0, errNotImplemented
}

// RevisionOf reports the active revision of one service.
func (p *OriginPolicy) RevisionOf(service string) int {
	return 0
}

// PendingEdits reports how many draft patterns one service holds.
func (p *OriginPolicy) PendingEdits(service string) int {
	return 0
}

// OriginCount reports how many active patterns one service holds.
func (p *OriginPolicy) OriginCount(service string) int {
	return 0
}

// ServiceCount reports how many services are registered.
func (p *OriginPolicy) ServiceCount() int {
	return 0
}

// Sequence reports the next logical sequence number.
func (p *OriginPolicy) Sequence() uint64 {
	return 0
}

// Stats reports the counters of the policy.
func (p *OriginPolicy) Stats() CORSStats {
	return CORSStats{}
}

// Snapshot exports services, revisions, patterns and counters.
func (p *OriginPolicy) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole policy state with a snapshot.
func (p *OriginPolicy) Restore(data []byte) error {
	return errNotImplemented
}

// corsSnapshot is the serialized form written by Snapshot.
type corsSnapshot struct {
	Config   CORSConfig
	Seq      uint64
	Services []serviceSnapshot
	Stats    CORSStats
}

// serviceSnapshot is one service inside a snapshot.
type serviceSnapshot struct {
	View     ServiceView
	Active   []OriginRule
	Draft    []OriginRule
	Revision int
}

// marshalCORSSnapshot encodes a snapshot.
func marshalCORSSnapshot(snap corsSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validCORSConfig reports whether the bounds are usable.
func validCORSConfig(cfg CORSConfig) bool {
	return cfg.MaxServices > 0 && cfg.MaxOriginsPerService > 0 && cfg.MaxCachedPreflights > 0 && cfg.MaxPatternLength > 0
}

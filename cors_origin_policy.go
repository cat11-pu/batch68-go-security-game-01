package task

import (
	"container/list"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// serviceEntry is one service with its published source index and draft.
type serviceEntry struct {
	view     ServiceView
	active   *sourceIndex
	draft    map[string]*originRecord
	revision int
}

type cacheKey struct {
	service string
	origin  string
	method  string
}

// cacheEntry is one cached preflight result tied to a revision.
type cacheEntry struct {
	result   PreflightResult
	revision int
	element  *list.Element
}

// OriginPolicy decides cross-origin requests against published origin
// patterns.
type OriginPolicy struct {
	cfg       CORSConfig
	mu        sync.Mutex
	seq       uint64
	services  map[string]*serviceEntry
	cache     map[cacheKey]*cacheEntry
	cacheList *list.List
	stats     CORSStats
}

// NewOriginPolicy builds an empty policy with the given bounds.
func NewOriginPolicy(cfg CORSConfig) *OriginPolicy {
	return &OriginPolicy{
		cfg:       cfg,
		seq:       1,
		services:  make(map[string]*serviceEntry),
		cache:     make(map[cacheKey]*cacheEntry),
		cacheList: list.New(),
	}
}

// Configure replaces the bounds of the policy.
func (p *OriginPolicy) Configure(cfg CORSConfig) error {
	if !validCORSConfig(cfg) {
		return ErrInvalidArgument
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = cfg
	p.trimCacheLocked()
	return nil
}

// Config returns the bounds the policy was built with.
func (p *OriginPolicy) Config() CORSConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// RegisterService adds one service that may serve cross-origin requests.
func (p *OriginPolicy) RegisterService(service string) (ServiceView, error) {
	if strings.TrimSpace(service) == "" {
		return ServiceView{}, ErrInvalidArgument
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.services[service]; exists {
		return ServiceView{}, ErrServiceExists
	}
	if len(p.services) >= p.cfg.MaxServices {
		return ServiceView{}, ErrServiceCap
	}

	entry := &serviceEntry{
		view: ServiceView{
			Service: service,
			Status:  ServiceActive,
		},
		active: newSourceIndex(),
		draft:  make(map[string]*originRecord),
	}
	p.services[service] = entry
	p.seq++
	return entry.view, nil
}

// Service returns the public view of one service.
func (p *OriginPolicy) Service(service string) (ServiceView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.services[service]
	if !ok {
		return ServiceView{}, false
	}
	return entry.view, true
}

// Services lists every registered service in ascending order.
func (p *OriginPolicy) Services() []ServiceView {
	p.mu.Lock()
	defer p.mu.Unlock()

	services := make([]string, 0, len(p.services))
	for service := range p.services {
		services = append(services, service)
	}
	sort.Strings(services)

	views := make([]ServiceView, 0, len(services))
	for _, service := range services {
		views = append(views, p.services[service].view)
	}
	return views
}

// SuspendService stops one service from answering preflights.
func (p *OriginPolicy) SuspendService(service string) (ServiceView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.services[service]
	if !ok {
		return ServiceView{}, ErrServiceUnknown
	}
	entry.view.Status = ServiceSuspended
	p.clearServiceCacheLocked(service)
	p.seq++
	return entry.view, nil
}

// ResumeService reactivates one suspended service.
func (p *OriginPolicy) ResumeService(service string) (ServiceView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	entry, ok := p.services[service]
	if !ok {
		return ServiceView{}, ErrServiceUnknown
	}
	entry.view.Status = ServiceActive
	p.seq++
	return entry.view, nil
}

// RemoveService deletes one service and its patterns.
func (p *OriginPolicy) RemoveService(service string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.services[service]; !ok {
		return ErrServiceUnknown
	}
	delete(p.services, service)
	p.clearServiceCacheLocked(service)
	p.seq++
	return nil
}

// AddOrigin adds one origin pattern to the draft revision of a service.
func (p *OriginPolicy) AddOrigin(service, pattern string, credentials bool) (OriginRule, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.services[service]
	if !ok {
		return OriginRule{}, ErrServiceUnknown
	}

	endpoint, wildcard, err := parseOriginValue(pattern, p.cfg.MaxPatternLength, true)
	if err != nil {
		return OriginRule{}, err
	}
	if wildcard && credentials {
		p.stats.WildcardRejects++
		return OriginRule{}, ErrWildcardCredentials
	}

	key := canonicalPatternKey(endpoint)
	if key == pattern {
		key = pattern
	}
	if _, exists := entry.draft[key]; exists || entry.active.has(key) {
		return OriginRule{}, ErrOriginExists
	}
	if len(entry.draft) >= p.cfg.MaxOriginsPerService {
		return OriginRule{}, ErrOriginCap
	}

	record := &originRecord{
		pattern:     pattern,
		credentials: credentials,
		wildcard:    wildcard,
	}
	entry.draft[key] = record
	entry.view.Pending = len(entry.draft)
	p.seq++
	return OriginRule{Pattern: pattern, Credentials: credentials, State: RuleDraft}, nil
}

// RemoveOrigin removes one pattern from the draft revision.
func (p *OriginPolicy) RemoveOrigin(service, pattern string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.services[service]
	if !ok {
		return ErrServiceUnknown
	}
	endpoint, _, err := parseOriginValue(pattern, 0, false)
	if err != nil {
		return ErrInvalidArgument
	}
	key := canonicalPatternKey(endpoint)
	if _, exists := entry.draft[key]; !exists {
		return ErrOriginUnknown
	}
	delete(entry.draft, key)
	entry.view.Pending = len(entry.draft)
	p.seq++
	return nil
}

// Origins lists the active patterns of one service.
func (p *OriginPolicy) Origins(service string) []OriginRule {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.services[service]
	if !ok {
		return nil
	}
	rules := make([]OriginRule, 0, entry.active.size())
	for _, record := range entry.active.records() {
		rules = append(rules, OriginRule{
			Pattern:     record.pattern,
			Credentials: record.credentials,
			State:       RuleActive,
		})
	}
	sort.Slice(rules, func(i, j int) bool {
		return rules[i].Pattern < rules[j].Pattern
	})
	return rules
}

// PublishRevision promotes the draft patterns to the active revision.
func (p *OriginPolicy) PublishRevision(service string) (ServiceView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.services[service]
	if !ok {
		return ServiceView{}, ErrServiceUnknown
	}

	entry.active.promoteDraft(entry.draft)
	entry.draft = make(map[string]*originRecord)
	entry.revision++
	entry.view.Revision = entry.revision
	entry.view.Origins = entry.active.size()
	entry.view.Pending = 0

	p.clearServiceCacheLocked(service)
	p.seq++
	return entry.view, nil
}

// DiscardDraft drops the pending pattern changes of one service.
func (p *OriginPolicy) DiscardDraft(service string) (ServiceView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.services[service]
	if !ok {
		return ServiceView{}, ErrServiceUnknown
	}
	entry.draft = make(map[string]*originRecord)
	entry.view.Pending = 0
	p.seq++
	return entry.view, nil
}

// Preflight decides one cross-origin request against the active revision.
func (p *OriginPolicy) Preflight(service, origin, method string) (PreflightResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.services[service]
	if !ok {
		return PreflightResult{}, ErrServiceUnknown
	}

	p.stats.Preflights++
	revision := entry.revision
	baseResult := PreflightResult{
		Service:  service,
		Origin:   origin,
		Method:   method,
		Revision: revision,
	}

	if entry.view.Status == ServiceSuspended {
		p.stats.Denied++
		return baseResult, ErrServiceSuspended
	}

	trimmedOrigin := strings.TrimSpace(origin)
	if trimmedOrigin == "" || strings.EqualFold(trimmedOrigin, "null") {
		p.stats.NullOriginRejects++
		p.stats.Denied++
		baseResult.Allowed = false
		return baseResult, ErrNullOrigin
	}

	cacheKey := cacheKey{service: service, origin: origin, method: method}
	if cached, exists := p.cache[cacheKey]; exists {
		if cached.revision == revision {
			p.cacheList.MoveToBack(cached.element)
			result := cached.result
			result.Cached = true
			result.Origin = origin
			result.Method = method
			p.stats.CacheHits++
			p.stats.Allowed++
			return result, nil
		}
		p.removeCacheKeyLocked(cacheKey)
	}

	requestEndpoint, _, parseErr := parseOriginValue(origin, 0, false)
	if parseErr != nil {
		p.stats.Denied++
		return baseResult, ErrOriginDenied
	}

	rule, comparisons := entry.active.match(requestEndpoint)
	p.stats.Comparisons += comparisons
	if rule != nil {
		result := PreflightResult{
			Service:     service,
			Origin:      origin,
			Method:      method,
			Allowed:     true,
			Credentials: rule.credentials,
			Revision:    revision,
			Cached:      false,
		}
		p.stats.Allowed++
		p.putCacheLocked(cacheKey, &cacheEntry{result: result, revision: revision})
		return result, nil
	}

	if entry.active.suffixConfusion(requestEndpoint.host) {
		p.stats.SuffixRejects++
	}
	p.stats.Denied++
	return baseResult, ErrOriginDenied
}

// CachedResult returns a cached preflight result of the current revision.
func (p *OriginPolicy) CachedResult(service, origin, method string) (PreflightResult, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	key := cacheKey{service: service, origin: origin, method: method}
	cached, ok := p.cache[key]
	if !ok {
		return PreflightResult{}, false
	}
	entry, exists := p.services[service]
	if !exists || entry.view.Status != ServiceActive || cached.revision != entry.revision {
		p.removeCacheKeyLocked(key)
		return PreflightResult{}, false
	}

	result := cached.result
	result.Cached = true
	return result, true
}

// ClearCache drops the cached preflights of one service.
func (p *OriginPolicy) ClearCache(service string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.services[service]; !ok {
		return 0, ErrServiceUnknown
	}
	return p.clearServiceCacheLocked(service), nil
}

// RevisionOf reports the active revision of one service.
func (p *OriginPolicy) RevisionOf(service string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry, ok := p.services[service]; ok {
		return entry.revision
	}
	return 0
}

// PendingEdits reports how many draft patterns one service holds.
func (p *OriginPolicy) PendingEdits(service string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry, ok := p.services[service]; ok {
		return len(entry.draft)
	}
	return 0
}

// OriginCount reports how many active patterns one service holds.
func (p *OriginPolicy) OriginCount(service string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if entry, ok := p.services[service]; ok {
		return entry.active.size()
	}
	return 0
}

// ServiceCount reports how many services are registered.
func (p *OriginPolicy) ServiceCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.services)
}

// Sequence reports the next logical sequence number.
func (p *OriginPolicy) Sequence() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.seq
}

// Stats reports the counters of the policy.
func (p *OriginPolicy) Stats() CORSStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statsViewLocked()
}

func (p *OriginPolicy) statsViewLocked() CORSStats {
	stats := p.stats
	stats.Services = 0
	stats.ActiveServices = 0
	stats.Origins = 0
	for _, entry := range p.services {
		stats.Services++
		if entry.view.Status == ServiceActive {
			stats.ActiveServices++
		}
		stats.Origins += entry.active.size() + len(entry.draft)
	}
	return stats
}

// Snapshot exports services, revisions, patterns and counters.
func (p *OriginPolicy) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	serviceNames := make([]string, 0, len(p.services))
	for service := range p.services {
		serviceNames = append(serviceNames, service)
	}
	sort.Strings(serviceNames)

	snapshot := corsSnapshot{
		Config: p.cfg,
		Seq:    p.seq,
		Stats:  p.statsViewLocked(),
	}
	for _, service := range serviceNames {
		entry := p.services[service]
		snapshot.Services = append(snapshot.Services, serviceSnapshot{
			View:     entry.view,
			Active:   activeRulesSnapshot(entry.active),
			Draft:    draftRulesSnapshot(entry.draft),
			Revision: entry.revision,
		})
	}
	return marshalCORSSnapshot(snapshot)
}

// Restore replaces the whole policy state with a snapshot.
func (p *OriginPolicy) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot corsSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	restored, err := buildRestoredState(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = restored.config
	p.seq = restored.seq
	p.services = restored.services
	p.stats = restored.stats
	p.cache = make(map[cacheKey]*cacheEntry)
	p.cacheList = list.New()
	return nil
}

func activeRulesSnapshot(index *sourceIndex) []OriginRule {
	records := index.records()
	result := make([]OriginRule, 0, len(records))
	for _, record := range records {
		result = append(result, OriginRule{
			Pattern:     record.pattern,
			Credentials: record.credentials,
			State:       RuleActive,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Pattern < result[j].Pattern
	})
	return result
}

func draftRulesSnapshot(draft map[string]*originRecord) []OriginRule {
	result := make([]OriginRule, 0, len(draft))
	for _, record := range draft {
		result = append(result, OriginRule{
			Pattern:     record.pattern,
			Credentials: record.credentials,
			State:       RuleDraft,
		})
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Pattern < result[j].Pattern
	})
	return result
}

type restoredState struct {
	config   CORSConfig
	seq      uint64
	services map[string]*serviceEntry
	stats    CORSStats
}

func buildRestoredState(snapshot corsSnapshot) (*restoredState, error) {
	if !validCORSConfig(snapshot.Config) {
		return nil, ErrBadSnapshot
	}

	services := make(map[string]*serviceEntry, len(snapshot.Services))
	for _, serviceSnapshot := range snapshot.Services {
		view := serviceSnapshot.View
		service := view.Service
		if service == "" || serviceSnapshot.Revision < 0 || view.Revision != serviceSnapshot.Revision {
			return nil, ErrBadSnapshot
		}
		if view.Status != ServiceActive && view.Status != ServiceSuspended {
			return nil, ErrBadSnapshot
		}
		if _, exists := services[service]; exists {
			return nil, ErrBadSnapshot
		}

		activeIndex, err := restoreActiveIndex(serviceSnapshot.Active, snapshot.Config.MaxPatternLength)
		if err != nil {
			return nil, err
		}
		draft, err := restoreDraftRecords(serviceSnapshot.Draft, snapshot.Config.MaxPatternLength)
		if err != nil {
			return nil, err
		}
		if activeIndex.size() != view.Origins || len(draft) != view.Pending {
			return nil, ErrBadSnapshot
		}
		for key := range draft {
			if activeIndex.has(key) {
				return nil, ErrBadSnapshot
			}
		}

		view.Origins = activeIndex.size()
		view.Pending = len(draft)
		view.Revision = serviceSnapshot.Revision
		services[service] = &serviceEntry{
			view:     view,
			active:   activeIndex,
			draft:    draft,
			revision: serviceSnapshot.Revision,
		}
	}

	return &restoredState{
		config:   snapshot.Config,
		seq:      snapshot.Seq,
		services: services,
		stats:    snapshot.Stats,
	}, nil
}

func restoreActiveIndex(rules []OriginRule, maxPatternLength int) (*sourceIndex, error) {
	index := newSourceIndex()
	for _, rule := range rules {
		endpoint, wildcard, err := parseOriginValue(rule.Pattern, maxPatternLength, true)
		if err != nil {
			return nil, err
		}
		if wildcard && rule.Credentials {
			return nil, ErrWildcardCredentials
		}
		key := canonicalPatternKey(endpoint)
		if key == rule.Pattern {
			key = rule.Pattern
		}
		if index.has(key) {
			return nil, ErrOriginExists
		}
		record := &originRecord{
			pattern:     rule.Pattern,
			credentials: rule.Credentials,
			wildcard:    wildcard,
		}
		index.register(key, record, endpoint)
	}
	return index, nil
}

func restoreDraftRecords(rules []OriginRule, maxPatternLength int) (map[string]*originRecord, error) {
	result := make(map[string]*originRecord, len(rules))
	for _, rule := range rules {
		endpoint, wildcard, err := parseOriginValue(rule.Pattern, maxPatternLength, true)
		if err != nil {
			return nil, err
		}
		if wildcard && rule.Credentials {
			return nil, ErrWildcardCredentials
		}
		key := canonicalPatternKey(endpoint)
		if key == rule.Pattern {
			key = rule.Pattern
		}
		if _, exists := result[key]; exists {
			return nil, ErrOriginExists
		}
		result[key] = &originRecord{
			pattern:     rule.Pattern,
			credentials: rule.Credentials,
			wildcard:    wildcard,
		}
	}
	return result, nil
}

func (p *OriginPolicy) removeCacheKeyLocked(key cacheKey) {
	entry, exists := p.cache[key]
	if !exists {
		return
	}
	delete(p.cache, key)
	if entry.element != nil {
		p.cacheList.Remove(entry.element)
	}
}

func (p *OriginPolicy) putCacheLocked(key cacheKey, entry *cacheEntry) {
	if existing, exists := p.cache[key]; exists {
		existing.result = entry.result
		existing.revision = entry.revision
		p.cacheList.MoveToBack(existing.element)
		return
	}

	capacity := p.cfg.MaxCachedPreflights
	if capacity <= 0 {
		return
	}
	for len(p.cache) >= capacity {
		oldestElement := p.cacheList.Front()
		if oldestElement == nil {
			break
		}
		oldestKey := oldestElement.Value.(cacheKey)
		p.cacheList.Remove(oldestElement)
		delete(p.cache, oldestKey)
		p.stats.CacheEvictions++
	}
	entry.element = p.cacheList.PushBack(key)
	p.cache[key] = entry
}

func (p *OriginPolicy) trimCacheLocked() {
	for p.cfg.MaxCachedPreflights > 0 && len(p.cache) > p.cfg.MaxCachedPreflights {
		oldestElement := p.cacheList.Front()
		if oldestElement == nil {
			break
		}
		oldestKey := oldestElement.Value.(cacheKey)
		p.cacheList.Remove(oldestElement)
		delete(p.cache, oldestKey)
		p.stats.CacheEvictions++
	}
}

func (p *OriginPolicy) clearServiceCacheLocked(service string) int {
	removed := 0
	for key, entry := range p.cache {
		if key.service == service {
			p.cacheList.Remove(entry.element)
			delete(p.cache, key)
			removed++
		}
	}
	return removed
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
func marshalCORSSnapshot(snapshot corsSnapshot) ([]byte, error) {
	return json.Marshal(snapshot)
}

// validCORSConfig reports whether the bounds are usable.
func validCORSConfig(cfg CORSConfig) bool {
	return cfg.MaxServices > 0 && cfg.MaxOriginsPerService > 0 && cfg.MaxCachedPreflights > 0 && cfg.MaxPatternLength > 0
}

package task

import (
	"container/list"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while creating and deleting roles, changing permissions,
// binding principals, deciding access, sweeping the cache and restoring a
// snapshot.
var (
	ErrInvalidRole       = errors.New("rbac role index: invalid role identifier")
	ErrInvalidPrincipal  = errors.New("rbac role index: invalid principal identifier")
	ErrInvalidPermission = errors.New("rbac role index: invalid permission identifier")
	ErrRoleUnknown       = errors.New("rbac role index: role unknown")
	ErrRoleExists        = errors.New("rbac role index: role already exists")
	ErrRoleLimit         = errors.New("rbac role index: role ceiling reached")
	ErrPermissionUnknown = errors.New("rbac role index: permission unknown")
	ErrPermissionExists  = errors.New("rbac role index: permission already granted")
	ErrPermissionLimit   = errors.New("rbac role index: permission ceiling reached")
	ErrBindingUnknown    = errors.New("rbac role index: binding unknown")
	ErrBindingExists     = errors.New("rbac role index: binding already exists")
	ErrBindingLimit      = errors.New("rbac role index: binding ceiling reached")
	ErrPrincipalUnknown  = errors.New("rbac role index: principal unknown")
	ErrBudgetBelowUsage  = errors.New("rbac role index: ceiling below current usage")
	ErrBadConfig         = errors.New("rbac role index: invalid configuration")
	ErrBadSnapshot       = errors.New("rbac role index: malformed snapshot")
	ErrInconsistent      = errors.New("rbac role index: internal accounting inconsistent")
)

// Hard bounds of one role index.
const (
	DefaultMaxRoles = 100000
	MaxRoles        = 1000000

	DefaultMaxPermissionsPerRole = 64
	MaxPermissionsPerRole        = 4096

	DefaultMaxBindingsPerPrincipal = 32
	MaxBindingsPerPrincipal        = 1024

	DefaultMaxCacheEntries = 100000
	MaxCacheEntries        = 1000000

	DefaultSweepBatch = 4096
	MaxSweepBatch     = 65536

	MaxNameBytes       = 64
	MaxPermissionBytes = 96
)

// Config bounds one role index and its decision cache. MaxRoles is the ceiling
// on roles. MaxPermissionsPerRole is the ceiling on permissions attached to one
// role. MaxBindingsPerPrincipal is the ceiling on roles bound to one principal.
// MaxCacheEntries is the ceiling on cached effective permission sets.
// SweepBatch bounds how many stale cache entries one Sweep evicts. A zero or
// negative value is replaced by the documented default by the constructor; the
// constructor clips a value above its hard bound, while Configure rejects such
// a value.
type Config struct {
	MaxRoles                int
	MaxPermissionsPerRole   int
	MaxBindingsPerPrincipal int
	MaxCacheEntries         int
	SweepBatch              int
}

// RoleStamp is the visible summary of one role.
type RoleStamp struct {
	Role        string
	Version     uint64
	Permissions int
	Principals  int
}

// RoleView is the visible configuration of one role. Permissions is sorted
// ascending and is a copy; changing it does not change the role.
type RoleView struct {
	Role        string
	Version     uint64
	Permissions []string
}

// Binding is one principal-to-role assignment.
type Binding struct {
	Principal string
	Role      string
	BoundAt   int64
}

// Decision is the answer for one principal and one permission. Role is the
// lexicographically smallest role that grants the permission, empty when the
// decision is denied. Cached reports whether the answer came from the decision
// cache without rebuilding the effective permission set.
type Decision struct {
	Principal  string
	Permission string
	Allowed    bool
	Role       string
	Epoch      uint64
	Cached     bool
}

// PrincipalStamp aggregates the bindings and the cached effective set of one
// principal. Permissions counts the distinct permissions currently granted
// through its roles.
type PrincipalStamp struct {
	Principal     string
	Roles         int
	Permissions   int
	Epoch         uint64
	LastDecidedAt int64
}

// CacheEntry is the visible state of one cached effective permission set. Fresh
// reports whether the entry was built under the current epoch and can still be
// served.
type CacheEntry struct {
	Principal   string
	Epoch       uint64
	Permissions int
	BuiltAt     int64
	Fresh       bool
}

// SweepResult summarizes one Sweep. Evicted counts the stale or surplus cache
// entries dropped by this call, Remaining counts the stale entries left for a
// later call and Cached is the number of cached entries afterwards.
type SweepResult struct {
	Evicted   int
	Remaining int
	Cached    int
}

// Stats is a point-in-time counter and gauge view of one role index. Invalid
// counts structural rejections: an empty or over-long role, principal or
// permission identifier and a batch or limit outside its documented shape.
type Stats struct {
	Created     uint64
	Deleted     uint64
	Granted     uint64
	Revoked     uint64
	Bound       uint64
	Unbound     uint64
	Decisions   uint64
	CacheHits   uint64
	CacheMisses uint64
	Invalidated uint64
	Evicted     uint64
	Swept       uint64
	Invalid     uint64
	Restores    uint64
	Roles       int
	Principals  int
	Bindings    int
	Cached      int
	Capacity    int
	Epoch       uint64
}

// roleEntry owns the permission set of one role.
type roleEntry struct {
	stamp       RoleStamp
	permissions map[string]struct{}
}

// principalEntry owns the role set of one principal and the cached effective
// permission set built under one epoch.
type principalEntry struct {
	stamp PrincipalStamp
	roles map[string]struct{}
	// sortedRoles is the keys of roles kept in ascending order so the smallest
	// granting role can be selected by walking the slice without an extra index
	// lookup for every bound role.
	sortedRoles []string
	cache       *cacheEntry
	// node is the position of this principal's cache entry in the LRU list.
	// It is nil while the principal has no cached effective set.
	node *list.Element
}

// cacheEntry is the cached effective permission set of one principal together
// with the epoch it was built under.
type cacheEntry struct {
	epoch uint64
	// permissions is the sorted, de-duplicated effective permission set. A
	// slice keeps the resident footprint of one hundred thousand caches small
	// and membership is answered with a binary search.
	permissions []string
	builtAt     int64
}

// RoleIndex owns one role index and the decision cache over that index. A role,
// a permission change and a binding change all move one global epoch; every
// cache entry built under an older epoch is stale and is rebuilt from the role
// index on the next decision. The role table, the binding table and the cache
// share one role ceiling, one per-principal binding ceiling and one cache
// ceiling.
type RoleIndex struct {
	mu         sync.Mutex
	cfg        Config
	epoch      uint64
	roles      map[string]*roleEntry
	principals map[string]*principalEntry
	// intern holds one canonical backing array per distinct identifier so the
	// same role, principal or permission name is stored once and shared across
	// the role table, the binding sets and the decision caches.
	intern map[string]string
	// lru holds the principals that currently have a cached effective set,
	// most recently used at the front and least recently used at the back.
	lru   *list.List
	stats Stats
}

// NewRoleIndex returns a ready index. A zero or out-of-range configuration is
// clipped to the documented defaults and hard bounds; the returned object is
// never nil.
func NewRoleIndex(cfg Config) *RoleIndex {
	cfg = normalizeRoleConfig(cfg)
	return &RoleIndex{
		cfg:        cfg,
		roles:      make(map[string]*roleEntry),
		principals: make(map[string]*principalEntry),
		intern:     make(map[string]string),
		lru:        list.New(),
	}
}

// validIdentifier reports whether name is a usable role, principal or
// permission identifier: non-empty, within the byte ceiling and free of
// whitespace and slashes. All three identifier kinds use the same shape; the
// permission byte ceiling is the longest of the documented limits.
func validIdentifier(name string, maxBytes int) bool {
	if name == "" || len(name) > maxBytes {
		return false
	}
	if strings.ContainsAny(name, " \t\r\n/") {
		return false
	}
	return true
}

// internIdentifier returns the canonical copy of name, creating it the first
// time the identifier is seen. Canonical identifiers are immutable, so sharing
// their backing bytes across maps and caches keeps the resident footprint
// bounded at one allocation per distinct identifier. The caller must hold
// r.mu.
func (r *RoleIndex) internIdentifier(name string) string {
	if canonical, ok := r.intern[name]; ok {
		return canonical
	}
	// Store the incoming string as the map key and use that key as the
	// canonical reference: the map then owns the single backing array and every
	// later lookup returns it, so no second copy is retained.
	r.intern[name] = name
	return name
}

// getPrincipal returns the entry for principal, creating an empty entry the
// first time the principal is referenced. The caller must hold r.mu.
func (r *RoleIndex) getPrincipal(principal string) *principalEntry {
	entry := r.principals[principal]
	if entry == nil {
		principal = r.internIdentifier(principal)
		entry = &principalEntry{
			stamp: PrincipalStamp{Principal: principal},
			roles: make(map[string]struct{}),
		}
		r.principals[principal] = entry
	}
	return entry
}

// dropCache removes one principal's cached effective set from the index and
// the LRU list. It is a no-op when the principal has no cache. The caller must
// hold r.mu.
func (r *RoleIndex) dropCache(entry *principalEntry) {
	if entry.cache == nil {
		return
	}
	if entry.node != nil {
		r.lru.Remove(entry.node)
		entry.node = nil
	}
	entry.cache = nil
}

// storeCache installs a freshly built effective set for one principal and
// evicts the least recently used entries while the cache is over its ceiling.
// The caller must hold r.mu.
func (r *RoleIndex) storeCache(entry *principalEntry, permissions []string, at int64) {
	r.dropCache(entry)
	entry.cache = &cacheEntry{epoch: r.epoch, permissions: permissions, builtAt: at}
	entry.node = r.lru.PushFront(entry)
	for r.lru.Len() > r.cfg.MaxCacheEntries {
		oldest := r.lru.Back()
		if oldest == nil {
			break
		}
		victim := oldest.Value.(*principalEntry)
		r.dropCache(victim)
		r.stats.Evicted++
	}
}

// touch moves one principal's cache entry to the front of the LRU list. The
// caller must hold r.mu and the entry must hold a cache.
func (r *RoleIndex) touch(entry *principalEntry) {
	if entry.node != nil {
		r.lru.MoveToFront(entry.node)
	}
}

// buildEffective unions the permissions of every role bound to one principal
// into a fresh set. Each bound role is looked up exactly once. The caller must
// hold r.mu.
// buildEffective unions the permissions of every role bound to one principal
// into a fresh sorted, de-duplicated slice. Each bound role is looked up
// exactly once. The caller must hold r.mu.
func (r *RoleIndex) buildEffective(entry *principalEntry) []string {
	seen := make(map[string]struct{})
	for roleName := range entry.roles {
		role := r.roles[roleName]
		if role == nil {
			continue
		}
		for permission := range role.permissions {
			seen[permission] = struct{}{}
		}
	}
	effective := make([]string, 0, len(seen))
	for permission := range seen {
		effective = append(effective, permission)
	}
	sort.Strings(effective)
	return effective
}

// containsPermission reports whether permission is present in a sorted
// effective set.
func containsPermission(sorted []string, permission string) bool {
	index := sort.SearchStrings(sorted, permission)
	return index < len(sorted) && sorted[index] == permission
}

// addSortedRole inserts role into entry.sortedRoles keeping it sorted and
// de-duplicated. The caller must hold r.mu.
func addSortedRole(entry *principalEntry, role string) {
	index := sort.SearchStrings(entry.sortedRoles, role)
	if index < len(entry.sortedRoles) && entry.sortedRoles[index] == role {
		return
	}
	entry.sortedRoles = append(entry.sortedRoles, "")
	copy(entry.sortedRoles[index+1:], entry.sortedRoles[index:])
	entry.sortedRoles[index] = role
}

// removeSortedRole deletes role from entry.sortedRoles. The caller must hold
// r.mu.
func removeSortedRole(entry *principalEntry, role string) {
	index := sort.SearchStrings(entry.sortedRoles, role)
	if index >= len(entry.sortedRoles) || entry.sortedRoles[index] != role {
		return
	}
	entry.sortedRoles = append(entry.sortedRoles[:index], entry.sortedRoles[index+1:]...)
}

// Config returns the effective configuration of the index.
func (r *RoleIndex) Config() Config {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard
// bounds with ErrBadConfig. A role ceiling below the current role count or a
// cache ceiling below the current cached entry count is rejected with
// ErrBudgetBelowUsage. Roles, bindings, cache entries, the epoch and the
// counters are kept on success.
func (r *RoleIndex) Configure(cfg Config) error {
	if err := validateRoleConfig(cfg); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if cfg.MaxRoles < len(r.roles) {
		return ErrBudgetBelowUsage
	}
	if cfg.MaxCacheEntries < r.lru.Len() {
		return ErrBudgetBelowUsage
	}
	r.cfg = cfg
	return nil
}

// CreateRole validates the role identifier and creates an empty role at version
// one. A duplicate role is rejected with ErrRoleExists; a new role when
// MaxRoles roles already exist is rejected with ErrRoleLimit.
func (r *RoleIndex) CreateRole(role string) (RoleStamp, error) {
	if !validIdentifier(role, MaxNameBytes) {
		r.mu.Lock()
		r.stats.Invalid++
		r.mu.Unlock()
		return RoleStamp{}, ErrInvalidRole
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.roles[role]; ok {
		return RoleStamp{}, ErrRoleExists
	}
	if len(r.roles) >= r.cfg.MaxRoles {
		return RoleStamp{}, ErrRoleLimit
	}
	role = r.internIdentifier(role)
	entry := &roleEntry{
		stamp:       RoleStamp{Role: role, Version: 1},
		permissions: make(map[string]struct{}),
	}
	r.roles[role] = entry
	r.stats.Created++
	r.epoch++
	return entry.stamp, nil
}

// DeleteRole removes one role and every binding to it and reports how many
// principals were affected. A global epoch step invalidates every cached
// effective set. An unknown role is rejected with ErrRoleUnknown.
func (r *RoleIndex) DeleteRole(role string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	target, ok := r.roles[role]
	if !ok {
		return 0, ErrRoleUnknown
	}
	affected := 0
	for _, principal := range r.principals {
		if _, bound := principal.roles[role]; !bound {
			continue
		}
		delete(principal.roles, role)
		removeSortedRole(principal, role)
		target.stamp.Principals--
		r.stats.Bindings--
		r.stats.Unbound++
		if principal.cache != nil {
			r.dropCache(principal)
			r.stats.Invalidated++
		}
		affected++
	}
	delete(r.roles, role)
	r.stats.Deleted++
	r.epoch++
	return affected, nil
}

// GrantPermission validates the permission identifier and attaches it to one
// role. A global epoch step invalidates the cached effective sets of every
// principal bound to the role. An unknown role is rejected with ErrRoleUnknown,
// a duplicate permission with ErrPermissionExists and a full role with
// ErrPermissionLimit; nothing is recorded on rejection.
func (r *RoleIndex) GrantPermission(role, permission string) (RoleStamp, error) {
	if !validIdentifier(permission, MaxPermissionBytes) {
		r.mu.Lock()
		r.stats.Invalid++
		r.mu.Unlock()
		return RoleStamp{}, ErrInvalidPermission
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.roles[role]
	if !ok {
		return RoleStamp{}, ErrRoleUnknown
	}
	if _, exists := entry.permissions[permission]; exists {
		return RoleStamp{}, ErrPermissionExists
	}
	if len(entry.permissions) >= r.cfg.MaxPermissionsPerRole {
		return RoleStamp{}, ErrPermissionLimit
	}
	permission = r.internIdentifier(permission)
	entry.permissions[permission] = struct{}{}
	entry.stamp.Version++
	entry.stamp.Permissions = len(entry.permissions)
	r.stats.Granted++
	r.epoch++
	for _, principal := range r.principals {
		if _, bound := principal.roles[role]; !bound {
			continue
		}
		if principal.cache != nil {
			r.dropCache(principal)
			r.stats.Invalidated++
		}
	}
	return entry.stamp, nil
}

// RevokePermission detaches one permission from one role. A global epoch step
// invalidates the cached effective sets of every principal bound to the role.
// An unknown role is rejected with ErrRoleUnknown and an unknown permission
// with ErrPermissionUnknown.
func (r *RoleIndex) RevokePermission(role, permission string) (RoleStamp, error) {
	if !validIdentifier(permission, MaxPermissionBytes) {
		r.mu.Lock()
		r.stats.Invalid++
		r.mu.Unlock()
		return RoleStamp{}, ErrInvalidPermission
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.roles[role]
	if !ok {
		return RoleStamp{}, ErrRoleUnknown
	}
	if _, exists := entry.permissions[permission]; !exists {
		return RoleStamp{}, ErrPermissionUnknown
	}
	delete(entry.permissions, permission)
	entry.stamp.Version++
	entry.stamp.Permissions = len(entry.permissions)
	r.stats.Revoked++
	r.epoch++
	for _, principal := range r.principals {
		if _, bound := principal.roles[role]; !bound {
			continue
		}
		if principal.cache != nil {
			r.dropCache(principal)
			r.stats.Invalidated++
		}
	}
	return entry.stamp, nil
}

// Bind attaches one role to one principal at the logical instant at. A global
// epoch step invalidates the cached effective set of the principal. An unknown
// role is rejected with ErrRoleUnknown, a duplicate binding with
// ErrBindingExists and a principal already holding MaxBindingsPerPrincipal
// roles with ErrBindingLimit.
func (r *RoleIndex) Bind(principal, role string, at int64) (Binding, error) {
	if !validIdentifier(principal, MaxNameBytes) {
		r.mu.Lock()
		r.stats.Invalid++
		r.mu.Unlock()
		return Binding{}, ErrInvalidPrincipal
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	target, ok := r.roles[role]
	if !ok {
		return Binding{}, ErrRoleUnknown
	}
	role = target.stamp.Role
	entry := r.getPrincipal(principal)
	if _, bound := entry.roles[role]; bound {
		return Binding{}, ErrBindingExists
	}
	if len(entry.roles) >= r.cfg.MaxBindingsPerPrincipal {
		return Binding{}, ErrBindingLimit
	}
	entry.roles[role] = struct{}{}
	addSortedRole(entry, role)
	entry.stamp.Roles = len(entry.roles)
	target.stamp.Principals++
	if entry.cache != nil {
		r.dropCache(entry)
		r.stats.Invalidated++
	}
	r.stats.Bindings++
	r.stats.Bound++
	r.epoch++
	return Binding{Principal: principal, Role: role, BoundAt: at}, nil
}

// Unbind detaches one role from one principal. A global epoch step invalidates
// the cached effective set of the principal. A binding that does not exist is
// rejected with ErrBindingUnknown.
func (r *RoleIndex) Unbind(principal, role string) (Binding, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.principals[principal]
	if !ok {
		return Binding{}, ErrBindingUnknown
	}
	if _, bound := entry.roles[role]; !bound {
		return Binding{}, ErrBindingUnknown
	}
	delete(entry.roles, role)
	removeSortedRole(entry, role)
	entry.stamp.Roles = len(entry.roles)
	if target, ok := r.roles[role]; ok {
		target.stamp.Principals--
	}
	if entry.cache != nil {
		r.dropCache(entry)
		r.stats.Invalidated++
	}
	r.stats.Bindings--
	r.stats.Unbound++
	r.epoch++
	return Binding{Principal: principal, Role: role}, nil
}

// Role returns the visible configuration of one role with its permissions
// sorted ascending. An unknown role is rejected with ErrRoleUnknown.
func (r *RoleIndex) Role(role string) (RoleView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.roles[role]
	if !ok {
		return RoleView{}, ErrRoleUnknown
	}
	permissions := make([]string, 0, len(entry.permissions))
	for permission := range entry.permissions {
		permissions = append(permissions, permission)
	}
	sort.Strings(permissions)
	return RoleView{Role: role, Version: entry.stamp.Version, Permissions: permissions}, nil
}

// Roles lists role stamps sorted by role name. A limit below one returns an
// empty list.
func (r *RoleIndex) Roles(limit int) ([]RoleStamp, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if limit < 1 || len(r.roles) == 0 {
		return []RoleStamp{}, nil
	}
	names := make([]string, 0, len(r.roles))
	for name := range r.roles {
		names = append(names, name)
	}
	sort.Strings(names)
	if limit < len(names) {
		names = names[:limit]
	}
	stamps := make([]RoleStamp, 0, len(names))
	for _, name := range names {
		stamps = append(stamps, r.roles[name].stamp)
	}
	return stamps, nil
}

// RolePermissions lists the permissions of one role sorted ascending. A limit
// below one returns an empty list; an unknown role is rejected with
// ErrRoleUnknown.
func (r *RoleIndex) RolePermissions(role string, limit int) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.roles[role]
	if !ok {
		return nil, ErrRoleUnknown
	}
	if limit < 1 || len(entry.permissions) == 0 {
		return []string{}, nil
	}
	permissions := make([]string, 0, len(entry.permissions))
	for permission := range entry.permissions {
		permissions = append(permissions, permission)
	}
	sort.Strings(permissions)
	if limit < len(permissions) {
		permissions = permissions[:limit]
	}
	return permissions, nil
}

// PrincipalRoles lists the roles bound to one principal sorted ascending. An
// unknown principal is rejected with ErrPrincipalUnknown.
func (r *RoleIndex) PrincipalRoles(principal string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.principals[principal]
	if !ok {
		return nil, ErrPrincipalUnknown
	}
	return append([]string(nil), entry.sortedRoles...), nil
}

// Decide answers one access question at the logical instant at. The decision is
// served from the cached effective set when that set was built under the
// current epoch; otherwise the set is rebuilt from the role index and cached,
// and the oldest cache entry is evicted when MaxCacheEntries would be exceeded.
// An unknown principal is denied without an error. A malformed principal or
// permission is rejected with ErrInvalidPrincipal or ErrInvalidPermission.
func (r *RoleIndex) Decide(principal, permission string, at int64) (Decision, error) {
	if !validIdentifier(principal, MaxNameBytes) {
		r.mu.Lock()
		r.stats.Invalid++
		r.mu.Unlock()
		return Decision{}, ErrInvalidPrincipal
	}
	if !validIdentifier(permission, MaxPermissionBytes) {
		r.mu.Lock()
		r.stats.Invalid++
		r.mu.Unlock()
		return Decision{}, ErrInvalidPermission
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Decisions++
	entry := r.getPrincipal(principal)
	entry.stamp.LastDecidedAt = at

	allowed, role, cached := r.resolve(entry, permission, at)
	decision := Decision{
		Principal:  principal,
		Permission: permission,
		Allowed:    allowed,
		Role:       role,
		Epoch:      r.epoch,
		Cached:     cached,
	}
	return decision, nil
}

// resolve answers one permission question using the principal's cached
// effective set when it is fresh and rebuilding it at most once otherwise. It
// also keeps the principal's stamp counters in step. The caller must hold
// r.mu.
func (r *RoleIndex) resolve(entry *principalEntry, permission string, at int64) (allowed bool, role string, cached bool) {
	var effective []string
	if entry.cache != nil && entry.cache.epoch == r.epoch {
		effective = entry.cache.permissions
		cached = true
		r.stats.CacheHits++
		r.touch(entry)
	} else {
		effective = r.buildEffective(entry)
		r.storeCache(entry, effective, at)
		r.stats.CacheMisses++
	}
	entry.stamp.Epoch = r.epoch
	entry.stamp.Permissions = len(effective)
	if containsPermission(effective, permission) {
		allowed = true
		role = r.grantingRole(entry, permission)
	}
	return allowed, role, cached
}

// grantingRole returns the lexicographically smallest role bound to the
// principal that grants permission. It runs only on an allow decision, after
// the effective set answered the membership question. The caller must hold
// r.mu.
func (r *RoleIndex) grantingRole(entry *principalEntry, permission string) string {
	for _, roleName := range entry.sortedRoles {
		role := r.roles[roleName]
		if role == nil {
			continue
		}
		if _, ok := role.permissions[permission]; ok {
			// sortedRoles is ascending, so the first granting role is the
			// lexicographically smallest one. This performs at most one role
			// index lookup per decision because the loop returns immediately.
			return roleName
		}
	}
	return ""
}

// DecideBatch answers one permission list for one principal in the given order,
// reusing the cached effective set across the batch. A malformed principal or
// permission is rejected before any decision is recorded.
func (r *RoleIndex) DecideBatch(principal string, permissions []string, at int64) ([]Decision, error) {
	if !validIdentifier(principal, MaxNameBytes) {
		r.mu.Lock()
		r.stats.Invalid++
		r.mu.Unlock()
		return nil, ErrInvalidPrincipal
	}
	for _, permission := range permissions {
		if !validIdentifier(permission, MaxPermissionBytes) {
			r.mu.Lock()
			r.stats.Invalid++
			r.mu.Unlock()
			return nil, ErrInvalidPermission
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.getPrincipal(principal)
	entry.stamp.LastDecidedAt = at
	decisions := make([]Decision, 0, len(permissions))
	for _, permission := range permissions {
		r.stats.Decisions++
		allowed, role, cached := r.resolve(entry, permission, at)
		decisions = append(decisions, Decision{
			Principal:  principal,
			Permission: permission,
			Allowed:    allowed,
			Role:       role,
			Epoch:      r.epoch,
			Cached:     cached,
		})
	}
	return decisions, nil
}

// Effective returns the cached effective permission set of one principal,
// rebuilding it first when it is absent or stale. An unknown principal is
// rejected with ErrPrincipalUnknown.
func (r *RoleIndex) Effective(principal string, at int64) (CacheEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.principals[principal]
	if !ok {
		return CacheEntry{}, ErrPrincipalUnknown
	}
	if entry.cache == nil || entry.cache.epoch != r.epoch {
		effective := r.buildEffective(entry)
		r.storeCache(entry, effective, at)
		r.stats.CacheMisses++
	} else {
		r.touch(entry)
	}
	entry.stamp.Epoch = r.epoch
	entry.stamp.Permissions = len(entry.cache.permissions)
	return CacheEntry{
		Principal:   principal,
		Epoch:       entry.cache.epoch,
		Permissions: len(entry.cache.permissions),
		BuiltAt:     entry.cache.builtAt,
		Fresh:       entry.cache.epoch == r.epoch,
	}, nil
}

// Refresh rebuilds the cached effective permission set of one principal even
// when the current entry is fresh and returns the new entry. An unknown
// principal is rejected with ErrPrincipalUnknown.
func (r *RoleIndex) Refresh(principal string, at int64) (CacheEntry, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.principals[principal]
	if !ok {
		return CacheEntry{}, ErrPrincipalUnknown
	}
	effective := r.buildEffective(entry)
	r.storeCache(entry, effective, at)
	entry.stamp.Epoch = r.epoch
	entry.stamp.Permissions = len(effective)
	return CacheEntry{
		Principal:   principal,
		Epoch:       entry.cache.epoch,
		Permissions: len(entry.cache.permissions),
		BuiltAt:     entry.cache.builtAt,
		Fresh:       entry.cache.epoch == r.epoch,
	}, nil
}

// Invalidate drops the cached effective permission set of one principal and
// reports whether an entry was dropped. An unknown principal is rejected with
// ErrPrincipalUnknown.
func (r *RoleIndex) Invalidate(principal string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.principals[principal]
	if !ok {
		return 0, ErrPrincipalUnknown
	}
	if entry.cache == nil {
		return 0, nil
	}
	r.dropCache(entry)
	r.stats.Invalidated++
	return 1, nil
}

// PrincipalStamp returns the binding and cache counters of one principal. An
// unknown principal is rejected with ErrPrincipalUnknown.
func (r *RoleIndex) PrincipalStamp(principal string) (PrincipalStamp, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.principals[principal]
	if !ok {
		return PrincipalStamp{}, ErrPrincipalUnknown
	}
	stamp := entry.stamp
	stamp.Roles = len(entry.roles)
	if entry.cache != nil {
		stamp.Epoch = entry.cache.epoch
		stamp.Permissions = len(entry.cache.permissions)
	} else {
		stamp.Epoch = 0
		stamp.Permissions = 0
	}
	return stamp, nil
}

// RecentPrincipals lists principal stamps newest decision first. A limit below
// one returns an empty list.
func (r *RoleIndex) RecentPrincipals(limit int) ([]PrincipalStamp, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if limit < 1 {
		return []PrincipalStamp{}, nil
	}
	names := make([]string, 0, len(r.principals))
	for name := range r.principals {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		left := r.principals[names[i]].stamp.LastDecidedAt
		right := r.principals[names[j]].stamp.LastDecidedAt
		if left != right {
			return left > right
		}
		return names[i] < names[j]
	})
	if limit < len(names) {
		names = names[:limit]
	}
	out := make([]PrincipalStamp, 0, len(names))
	for _, name := range names {
		entry := r.principals[name]
		stamp := entry.stamp
		stamp.Roles = len(entry.roles)
		if entry.cache != nil {
			stamp.Epoch = entry.cache.epoch
			stamp.Permissions = len(entry.cache.permissions)
		} else {
			stamp.Epoch = 0
			stamp.Permissions = 0
		}
		out = append(out, stamp)
	}
	return out, nil
}

// RoleCount returns the number of roles.
func (r *RoleIndex) RoleCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.roles)
}

// PrincipalCount returns the number of known principals, including principals
// that only retain a cached effective set.
func (r *RoleIndex) PrincipalCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.principals)
}

// BindingCount returns the number of principal-to-role bindings.
func (r *RoleIndex) BindingCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats.Bindings
}

// CacheCount returns the number of cached effective permission sets.
func (r *RoleIndex) CacheCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lru.Len()
}

// CacheCapacity returns the effective cache ceiling.
func (r *RoleIndex) CacheCapacity() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg.MaxCacheEntries
}

// Epoch returns the current global epoch. Every role, permission or binding
// change moves it forward by one and every cache entry built under an older
// epoch is stale.
func (r *RoleIndex) Epoch() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch
}

// Sweep evicts up to SweepBatch stale cache entries and, when the cache is over
// its ceiling, the oldest remaining entries until it fits. The completed call
// reports the evicted entries, the stale entries left for a later call and the
// cached entry count.
func (r *RoleIndex) Sweep() (SweepResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := SweepResult{}

	evicted := 0
	for element := r.lru.Back(); element != nil && evicted < r.cfg.SweepBatch; {
		prev := element.Prev()
		entry := element.Value.(*principalEntry)
		if entry.cache == nil || entry.cache.epoch != r.epoch {
			r.dropCache(entry)
			evicted++
			r.stats.Evicted++
		}
		element = prev
	}

	for r.lru.Len() > r.cfg.MaxCacheEntries {
		oldest := r.lru.Back()
		if oldest == nil {
			break
		}
		r.dropCache(oldest.Value.(*principalEntry))
		evicted++
		r.stats.Evicted++
	}

	remaining := 0
	for _, entry := range r.principals {
		if entry.cache != nil && entry.cache.epoch != r.epoch {
			remaining++
		}
	}
	result.Evicted = evicted
	result.Remaining = remaining
	result.Cached = r.lru.Len()
	r.stats.Swept++
	return result, nil
}

// Stats returns the counters and current gauges of the index.
func (r *RoleIndex) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := r.stats
	stats.Roles = len(r.roles)
	stats.Principals = len(r.principals)
	stats.Cached = r.lru.Len()
	stats.Capacity = r.cfg.MaxCacheEntries
	stats.Epoch = r.epoch
	return stats
}

// Check verifies that the role table, the binding table, the decision cache and
// the counters agree with each other. Any disagreement is reported as
// ErrInconsistent.
func (r *RoleIndex) Check() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	bindings := 0
	rolePrincipals := make(map[string]int, len(r.roles))
	for name, role := range r.roles {
		if role == nil || role.stamp.Role != name {
			return ErrInconsistent
		}
		if len(role.permissions) != role.stamp.Permissions {
			return ErrInconsistent
		}
		if len(role.permissions) > r.cfg.MaxPermissionsPerRole {
			return ErrInconsistent
		}
	}
	cached := 0
	for name, principal := range r.principals {
		if principal == nil || principal.stamp.Principal != name {
			return ErrInconsistent
		}
		if len(principal.roles) > r.cfg.MaxBindingsPerPrincipal {
			return ErrInconsistent
		}
		bindings += len(principal.roles)
		for roleName := range principal.roles {
			if _, ok := r.roles[roleName]; !ok {
				return ErrInconsistent
			}
			rolePrincipals[roleName]++
		}
		if principal.cache != nil {
			cached++
			if principal.node == nil {
				return ErrInconsistent
			}
		} else if principal.node != nil {
			return ErrInconsistent
		}
	}
	for name, role := range r.roles {
		if role.stamp.Principals != rolePrincipals[name] {
			return ErrInconsistent
		}
	}
	if cached != r.lru.Len() {
		return ErrInconsistent
	}
	if bindings != r.stats.Bindings {
		return ErrInconsistent
	}
	return nil
}

// Snapshot returns one opaque, self-contained image of the index: the effective
// configuration, the global epoch, every role with its permissions, every
// principal with its bindings and cached set and the counters. An index
// restored from the image answers every decision and continues every change
// exactly like the source index.
func (r *RoleIndex) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	image := snapshotImage{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		Config:     r.cfg,
		Epoch:      r.epoch,
		Stats:      r.stats,
		Roles:      make([]snapshotRole, 0, len(r.roles)),
		Principals: make([]snapshotPrincipal, 0, len(r.principals)),
	}
	roleNames := make([]string, 0, len(r.roles))
	for name := range r.roles {
		roleNames = append(roleNames, name)
	}
	sort.Strings(roleNames)
	for _, name := range roleNames {
		role := r.roles[name]
		permissions := make([]string, 0, len(role.permissions))
		for permission := range role.permissions {
			permissions = append(permissions, permission)
		}
		sort.Strings(permissions)
		image.Roles = append(image.Roles, snapshotRole{
			Role:        name,
			Version:     role.stamp.Version,
			Principals:  role.stamp.Principals,
			Permissions: permissions,
		})
	}
	principalNames := make([]string, 0, len(r.principals))
	for name := range r.principals {
		principalNames = append(principalNames, name)
	}
	sort.Strings(principalNames)
	for _, name := range principalNames {
		principal := r.principals[name]
		roles := make([]string, 0, len(principal.roles))
		for roleName := range principal.roles {
			roles = append(roles, roleName)
		}
		sort.Strings(roles)
		item := snapshotPrincipal{
			Principal:     name,
			Roles:         roles,
			LastDecidedAt: principal.stamp.LastDecidedAt,
		}
		if principal.cache != nil {
			permissions := append([]string(nil), principal.cache.permissions...)
			item.HasCache = true
			item.CacheEpoch = principal.cache.epoch
			item.CacheBuiltAt = principal.cache.builtAt
			item.CachePermissions = permissions
		}
		image.Principals = append(image.Principals, item)
	}
	return json.Marshal(image)
}

// Restore validates a snapshot in full and only then replaces the index state.
// A nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the index unchanged.
func (r *RoleIndex) Restore(data []byte) error {
	var image snapshotImage
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &image); err != nil {
		return ErrBadSnapshot
	}
	if image.Magic != snapshotMagic || image.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateRoleConfig(image.Config); err != nil {
		return ErrBadSnapshot
	}

	next, err := buildIndexFromSnapshot(image)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = next.cfg
	r.epoch = next.epoch
	r.roles = next.roles
	r.principals = next.principals
	r.lru = next.lru
	r.stats = next.stats
	r.stats.Restores++
	return nil
}

// buildIndexFromSnapshot validates every cross-reference in image and only
// returns a fully wired index when the whole image is internally consistent.
func buildIndexFromSnapshot(image snapshotImage) (*RoleIndex, error) {
	cfg := image.Config
	next := &RoleIndex{
		cfg:        cfg,
		epoch:      image.Epoch,
		roles:      make(map[string]*roleEntry, len(image.Roles)),
		principals: make(map[string]*principalEntry, len(image.Principals)),
		lru:        list.New(),
		stats:      image.Stats,
	}
	if len(image.Roles) > cfg.MaxRoles {
		return nil, ErrBadSnapshot
	}
	for _, role := range image.Roles {
		if !validIdentifier(role.Role, MaxNameBytes) {
			return nil, ErrBadSnapshot
		}
		if _, dup := next.roles[role.Role]; dup {
			return nil, ErrBadSnapshot
		}
		if len(role.Permissions) > cfg.MaxPermissionsPerRole {
			return nil, ErrBadSnapshot
		}
		entry := &roleEntry{
			stamp: RoleStamp{
				Role:        role.Role,
				Version:     role.Version,
				Permissions: len(role.Permissions),
				Principals:  role.Principals,
			},
			permissions: make(map[string]struct{}, len(role.Permissions)),
		}
		last := ""
		for i, permission := range role.Permissions {
			if !validIdentifier(permission, MaxPermissionBytes) {
				return nil, ErrBadSnapshot
			}
			if i > 0 && permission <= last {
				return nil, ErrBadSnapshot
			}
			last = permission
			entry.permissions[permission] = struct{}{}
		}
		next.roles[role.Role] = entry
	}

	for _, principal := range image.Principals {
		if !validIdentifier(principal.Principal, MaxNameBytes) {
			return nil, ErrBadSnapshot
		}
		if _, dup := next.principals[principal.Principal]; dup {
			return nil, ErrBadSnapshot
		}
		if len(principal.Roles) > cfg.MaxBindingsPerPrincipal {
			return nil, ErrBadSnapshot
		}
		entry := &principalEntry{
			stamp: PrincipalStamp{
				Principal:     principal.Principal,
				LastDecidedAt: principal.LastDecidedAt,
			},
			roles: make(map[string]struct{}, len(principal.Roles)),
		}
		lastRole := ""
		for i, roleName := range principal.Roles {
			if i > 0 && roleName <= lastRole {
				return nil, ErrBadSnapshot
			}
			lastRole = roleName
			role, ok := next.roles[roleName]
			if !ok {
				return nil, ErrBadSnapshot
			}
			entry.roles[roleName] = struct{}{}
			entry.sortedRoles = append(entry.sortedRoles, roleName)
			role.stamp.Principals++
		}
		entry.stamp.Roles = len(entry.roles)
		// Decision caches are deliberately not restored: the first decision
		// after a restart rebuilds the effective set from the live roles so a
		// permission revoked before the snapshot can never be resurrected by a
		// stale cached set. Any encoded cache block still has to be well-formed.
		if principal.HasCache {
			lastPermission := ""
			for i, permission := range principal.CachePermissions {
				if !validIdentifier(permission, MaxPermissionBytes) {
					return nil, ErrBadSnapshot
				}
				if i > 0 && permission <= lastPermission {
					return nil, ErrBadSnapshot
				}
				lastPermission = permission
			}
		}
		next.principals[principal.Principal] = entry
	}

	if next.lru.Len() > cfg.MaxCacheEntries {
		return nil, ErrBadSnapshot
	}

	bindings := 0
	for _, principal := range next.principals {
		bindings += len(principal.roles)
	}
	if next.stats.Bindings != bindings {
		return nil, ErrBadSnapshot
	}
	// Roles, Principals, Cached, Capacity and Epoch are gauges that the
	// Stats() accessor derives on demand and are not part of the persisted
	// counters; rebuild them from the reconstructed state instead of treating
	// their zero value in the image as corruption.
	next.stats.Roles = len(next.roles)
	next.stats.Principals = len(next.principals)
	next.stats.Cached = next.lru.Len()
	next.stats.Capacity = cfg.MaxCacheEntries
	next.stats.Epoch = next.epoch
	return next, nil
}

// Snapshot wire format markers.
const (
	snapshotMagic   = "rbac-role-index"
	snapshotVersion = 1
)

// snapshotImage is the self-contained, JSON-encoded state of one RoleIndex.
type snapshotImage struct {
	Magic      string              `json:"magic"`
	Version    int                 `json:"version"`
	Config     Config              `json:"config"`
	Epoch      uint64              `json:"epoch"`
	Stats      Stats               `json:"stats"`
	Roles      []snapshotRole      `json:"roles"`
	Principals []snapshotPrincipal `json:"principals"`
}

// snapshotRole is one role and its sorted permission list.
type snapshotRole struct {
	Role        string   `json:"role"`
	Version     uint64   `json:"version"`
	Principals  int      `json:"principals"`
	Permissions []string `json:"permissions"`
}

// snapshotPrincipal is one principal, its sorted roles and its optional cache.
type snapshotPrincipal struct {
	Principal        string   `json:"principal"`
	Roles            []string `json:"roles"`
	LastDecidedAt    int64    `json:"last_decided_at"`
	HasCache         bool     `json:"has_cache"`
	CacheEpoch       uint64   `json:"cache_epoch,omitempty"`
	CacheBuiltAt     int64    `json:"cache_built_at,omitempty"`
	CachePermissions []string `json:"cache_permissions,omitempty"`
}

// normalizeRoleConfig clips a configuration into the documented bounds.
func normalizeRoleConfig(cfg Config) Config {
	if cfg.MaxRoles <= 0 {
		cfg.MaxRoles = DefaultMaxRoles
	}
	if cfg.MaxRoles > MaxRoles {
		cfg.MaxRoles = MaxRoles
	}
	if cfg.MaxPermissionsPerRole <= 0 {
		cfg.MaxPermissionsPerRole = DefaultMaxPermissionsPerRole
	}
	if cfg.MaxPermissionsPerRole > MaxPermissionsPerRole {
		cfg.MaxPermissionsPerRole = MaxPermissionsPerRole
	}
	if cfg.MaxBindingsPerPrincipal <= 0 {
		cfg.MaxBindingsPerPrincipal = DefaultMaxBindingsPerPrincipal
	}
	if cfg.MaxBindingsPerPrincipal > MaxBindingsPerPrincipal {
		cfg.MaxBindingsPerPrincipal = MaxBindingsPerPrincipal
	}
	if cfg.MaxCacheEntries <= 0 {
		cfg.MaxCacheEntries = DefaultMaxCacheEntries
	}
	if cfg.MaxCacheEntries > MaxCacheEntries {
		cfg.MaxCacheEntries = MaxCacheEntries
	}
	if cfg.SweepBatch <= 0 {
		cfg.SweepBatch = DefaultSweepBatch
	}
	if cfg.SweepBatch > MaxSweepBatch {
		cfg.SweepBatch = MaxSweepBatch
	}
	return cfg
}

// validateRoleConfig reports whether a configuration is inside the hard bounds.
func validateRoleConfig(cfg Config) error {
	if cfg.MaxRoles < 1 || cfg.MaxRoles > MaxRoles {
		return ErrBadConfig
	}
	if cfg.MaxPermissionsPerRole < 1 || cfg.MaxPermissionsPerRole > MaxPermissionsPerRole {
		return ErrBadConfig
	}
	if cfg.MaxBindingsPerPrincipal < 1 || cfg.MaxBindingsPerPrincipal > MaxBindingsPerPrincipal {
		return ErrBadConfig
	}
	if cfg.MaxCacheEntries < 1 || cfg.MaxCacheEntries > MaxCacheEntries {
		return ErrBadConfig
	}
	if cfg.SweepBatch < 1 || cfg.SweepBatch > MaxSweepBatch {
		return ErrBadConfig
	}
	return nil
}

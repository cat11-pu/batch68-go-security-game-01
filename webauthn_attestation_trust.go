package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported by the attestation trust service.
var (
	ErrInvalidArgument       = errors.New("invalid argument")
	ErrRootUnknown           = errors.New("trust root not registered")
	ErrRootExists            = errors.New("trust root already registered")
	ErrRootRevoked           = errors.New("trust root revoked")
	ErrRootCap               = errors.New("trust root capacity exhausted")
	ErrTenantMismatch        = errors.New("tenant mismatch")
	ErrChainTooDeep          = errors.New("attestation chain too deep")
	ErrChainBroken           = errors.New("attestation chain does not reach the root")
	ErrAAGUIDDenied          = errors.New("authenticator model not allowed")
	ErrAAGUIDCap             = errors.New("authenticator model capacity exhausted")
	ErrPolicyGenerationStale = errors.New("policy generation stale")
	ErrAttestationDuplicate  = errors.New("attestation already submitted")
	ErrAttestationCap        = errors.New("attestation capacity exhausted")
	ErrBadSnapshot           = errors.New("malformed snapshot")
)

// Root, policy and attestation states kept by the service.
const (
	RootActive         = "active"
	RootRevoked        = "revoked"
	PolicyActive       = "active"
	PolicyStale        = "stale"
	PolicyRevoked      = "revoked"
	AttestationActive  = "active"
	AttestationRetired = "retired"
)

// TrustConfig bounds one attestation trust service.
type TrustConfig struct {
	MaxRoots          int
	MaxRootsPerTenant int
	MaxChainDepth     int
	MaxAAGUIDs        int
	MaxAttestations   int
	MaxComparisons    int
}

// RootView reports the observable state of one trust root.
type RootView struct {
	ID           string
	Tenant       string
	State        string
	Attestations int
}

// PolicyView reports the observable state of one authenticator policy.
type PolicyView struct {
	AAGUID     string
	Tenant     string
	Generation int
	State      string
}

// AttestationRequest is one attestation submitted for verification.
type AttestationRequest struct {
	ID     string
	Tenant string
	AAGUID string
	Root   string
	Chain  []string
}

// AttestationView reports the observable state of one submitted attestation.
type AttestationView struct {
	ID          string
	Tenant      string
	AAGUID      string
	Root        string
	ChainDepth  int
	Comparisons int
	State       string
}

// TrustStats counts the activity of one trust service.
type TrustStats struct {
	Roots         int
	Policies      int
	Attestations  int
	Verifications int
	Rejections    int
	Revocations   int
	Duplicates    int
	Comparisons   int
}

type policyKey struct {
	AAGUID string
	Tenant string
}

// rootEntry is one registered trust root.
type rootEntry struct {
	view RootView
}

// policyEntry is one allowed authenticator model.
type policyEntry struct {
	view PolicyView
}

// tenantEntry is the policy generation of one tenant.
type tenantEntry struct {
	generation int
}

// AttestationTrust verifies WebAuthn attestation chains and model policies.
type AttestationTrust struct {
	cfg          TrustConfig
	mu           sync.Mutex
	sequence     uint64
	roots        map[string]*rootEntry
	policies     map[policyKey]*policyEntry
	tenants      map[string]*tenantEntry
	attestations map[string]AttestationView
	stats        TrustStats
}

// NewAttestationTrust builds an empty trust service with the given bounds.
func NewAttestationTrust(cfg TrustConfig) *AttestationTrust {
	return &AttestationTrust{
		cfg:          cfg,
		sequence:     1,
		roots:        make(map[string]*rootEntry),
		policies:     make(map[policyKey]*policyEntry),
		tenants:      make(map[string]*tenantEntry),
		attestations: make(map[string]AttestationView),
	}
}

// Configure replaces the bounds of the trust service.
func (t *AttestationTrust) Configure(cfg TrustConfig) error {
	if !validTrustConfig(cfg) {
		return ErrInvalidArgument
	}

	t.mu.Lock()
	t.cfg = cfg
	t.mu.Unlock()
	return nil
}

// Config returns the bounds the trust service was built with.
func (t *AttestationTrust) Config() TrustConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cfg
}

// RegisterRoot registers one attestation trust root for a tenant.
func (t *AttestationTrust) RegisterRoot(id, tenant string) (RootView, error) {
	if id == "" || tenant == "" {
		return RootView{}, ErrInvalidArgument
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if _, exists := t.roots[id]; exists {
		return RootView{}, ErrRootExists
	}
	if len(t.roots) >= t.cfg.MaxRoots {
		return RootView{}, ErrRootCap
	}
	if t.tenantRootCountLocked(tenant) >= t.cfg.MaxRootsPerTenant {
		return RootView{}, ErrRootCap
	}

	entry := &rootEntry{view: RootView{
		ID:     id,
		Tenant: tenant,
		State:  RootActive,
	}}
	t.roots[id] = entry
	t.sequence++
	return entry.view, nil
}

// RevokeRoot revokes one trust root.
func (t *AttestationTrust) RevokeRoot(id string) error {
	if id == "" {
		return ErrInvalidArgument
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	root, ok := t.roots[id]
	if !ok {
		return ErrRootUnknown
	}
	if root.view.State == RootRevoked {
		return ErrRootRevoked
	}

	root.view.State = RootRevoked
	t.stats.Revocations++
	t.sequence++
	return nil
}

// Root returns the public view of one trust root.
func (t *AttestationTrust) Root(id string) (RootView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	root, ok := t.roots[id]
	if !ok {
		return RootView{}, false
	}
	return root.view, true
}

// RegisterPolicy allows one authenticator model for a tenant.
func (t *AttestationTrust) RegisterPolicy(aaguid, tenant string) (PolicyView, error) {
	if aaguid == "" || tenant == "" {
		return PolicyView{}, ErrInvalidArgument
	}

	key := policyKey{AAGUID: aaguid, Tenant: tenant}

	t.mu.Lock()
	defer t.mu.Unlock()

	if _, exists := t.policies[key]; !exists && len(t.policies) >= t.cfg.MaxAAGUIDs {
		return PolicyView{}, ErrAAGUIDCap
	}

	tenantState := t.tenants[tenant]
	if tenantState == nil {
		tenantState = &tenantEntry{}
		t.tenants[tenant] = tenantState
	}

	entry := t.policies[key]
	if entry == nil {
		entry = &policyEntry{}
		t.policies[key] = entry
	}
	entry.view = PolicyView{
		AAGUID:     aaguid,
		Tenant:     tenant,
		Generation: tenantState.generation,
		State:      PolicyActive,
	}
	t.sequence++
	return entry.view, nil
}

// RevokePolicy removes one authenticator model from the allow list.
func (t *AttestationTrust) RevokePolicy(aaguid, tenant string) error {
	if aaguid == "" || tenant == "" {
		return ErrInvalidArgument
	}

	key := policyKey{AAGUID: aaguid, Tenant: tenant}

	t.mu.Lock()
	defer t.mu.Unlock()

	policy, ok := t.policies[key]
	if !ok {
		return ErrAAGUIDDenied
	}
	if policy.view.State == PolicyRevoked {
		return ErrAAGUIDDenied
	}

	policy.view.State = PolicyRevoked
	t.sequence++
	return nil
}

// Policy returns the public view of one authenticator policy.
func (t *AttestationTrust) Policy(aaguid, tenant string) (PolicyView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	policy, ok := t.policies[policyKey{AAGUID: aaguid, Tenant: tenant}]
	if !ok {
		return PolicyView{}, false
	}
	return policy.view, true
}

// RotatePolicyGeneration advances the policy generation of one tenant.
func (t *AttestationTrust) RotatePolicyGeneration(tenant string) (int, error) {
	if tenant == "" {
		return 0, ErrInvalidArgument
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	tenantState := t.tenants[tenant]
	if tenantState == nil {
		tenantState = &tenantEntry{}
		t.tenants[tenant] = tenantState
	}
	tenantState.generation++

	for _, policy := range t.policies {
		if policy.view.Tenant == tenant && policy.view.State == PolicyActive {
			policy.view.State = PolicyStale
		}
	}

	t.sequence++
	return tenantState.generation, nil
}

// PolicyGeneration reports the current policy generation of one tenant.
func (t *AttestationTrust) PolicyGeneration(tenant string) (int, error) {
	if tenant == "" {
		return 0, ErrInvalidArgument
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	tenantState := t.tenants[tenant]
	if tenantState == nil {
		return 0, nil
	}
	return tenantState.generation, nil
}

// SubmitAttestation verifies one attestation chain and records it once.
func (t *AttestationTrust) SubmitAttestation(req AttestationRequest) (AttestationView, error) {
	if req.ID == "" || req.Tenant == "" || req.AAGUID == "" || req.Root == "" {
		return AttestationView{}, ErrInvalidArgument
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.stats.Verifications++

	if recorded, ok := t.attestations[req.ID]; ok {
		t.stats.Duplicates++
		t.stats.Rejections++
		return recorded, ErrAttestationDuplicate
	}

	if len(t.attestations) >= t.cfg.MaxAttestations {
		t.stats.Rejections++
		return AttestationView{}, ErrAttestationCap
	}

	root, depth, comparisons, err := t.verifyChainLocked(req.Root, req.Chain)
	t.stats.Comparisons += comparisons
	if err != nil {
		t.stats.Rejections++
		return AttestationView{}, err
	}

	if root.view.Tenant != req.Tenant {
		t.stats.Rejections++
		return AttestationView{}, ErrTenantMismatch
	}

	policy, ok := t.policies[policyKey{AAGUID: req.AAGUID, Tenant: req.Tenant}]
	if !ok {
		t.stats.Rejections++
		return AttestationView{}, ErrAAGUIDDenied
	}

	currentGeneration := 0
	if tenantState := t.tenants[req.Tenant]; tenantState != nil {
		currentGeneration = tenantState.generation
	}

	if policy.view.State == PolicyRevoked {
		t.stats.Rejections++
		return AttestationView{}, ErrAAGUIDDenied
	}
	if policy.view.Generation != currentGeneration || policy.view.State == PolicyStale {
		t.stats.Rejections++
		return AttestationView{}, ErrPolicyGenerationStale
	}
	if policy.view.State != PolicyActive {
		t.stats.Rejections++
		return AttestationView{}, ErrAAGUIDDenied
	}

	view := AttestationView{
		ID:          req.ID,
		Tenant:      req.Tenant,
		AAGUID:      req.AAGUID,
		Root:        req.Root,
		ChainDepth:  depth,
		Comparisons: comparisons,
		State:       AttestationActive,
	}
	t.attestations[req.ID] = view
	root.view.Attestations++
	t.sequence++

	return view, nil
}

// Attestation returns the public view of one submitted attestation.
func (t *AttestationTrust) Attestation(id string) (AttestationView, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	attestation, ok := t.attestations[id]
	if !ok {
		return AttestationView{}, false
	}
	return attestation, true
}

// VerifyChain verifies one certificate chain against a registered root.
func (t *AttestationTrust) VerifyChain(rootID string, chain []string) (int, error) {
	if rootID == "" {
		return 0, ErrInvalidArgument
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	t.stats.Verifications++

	_, depth, comparisons, err := t.verifyChainLocked(rootID, chain)
	t.stats.Comparisons += comparisons
	if err != nil {
		t.stats.Rejections++
		return depth, err
	}
	return depth, nil
}

// RetireAttestation retires one submitted attestation without releasing its
// one-time dedup identity.
func (t *AttestationTrust) RetireAttestation(id string) error {
	if id == "" {
		return ErrInvalidArgument
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	attestation, ok := t.attestations[id]
	if !ok {
		return ErrInvalidArgument
	}
	if attestation.State == AttestationRetired {
		return nil
	}

	attestation.State = AttestationRetired
	t.attestations[id] = attestation
	t.sequence++
	return nil
}

// RootCount reports how many trust roots are registered.
func (t *AttestationTrust) RootCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.roots)
}

// TenantRootCount reports how many trust roots one tenant registered.
func (t *AttestationTrust) TenantRootCount(tenant string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tenantRootCountLocked(tenant)
}

// AAGUIDCount reports how many authenticator models one tenant allows.
func (t *AttestationTrust) AAGUIDCount(tenant string) int {
	t.mu.Lock()
	defer t.mu.Unlock()

	count := 0
	for _, policy := range t.policies {
		if policy.view.Tenant == tenant {
			count++
		}
	}
	return count
}

// AttestationCount reports how many attestations are recorded.
func (t *AttestationTrust) AttestationCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.attestations)
}

// Stats reports the counters of the trust service.
func (t *AttestationTrust) Stats() TrustStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	stats := t.stats
	stats.Roots = len(t.roots)
	stats.Policies = len(t.policies)
	stats.Attestations = len(t.attestations)
	return stats
}

// Snapshot exports roots, policies, attestation dedup state and counters.
func (t *AttestationTrust) Snapshot() ([]byte, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	snap := trustSnapshot{
		Config:            t.cfg,
		Sequence:          t.sequence,
		TenantGenerations: make(map[string]int, len(t.tenants)),
		Stats:             t.stats,
		Roots:             make([]RootView, 0, len(t.roots)),
		Policies:          make([]PolicyView, 0, len(t.policies)),
		Attestations:      make([]AttestationView, 0, len(t.attestations)),
	}
	snap.Stats.Roots = len(t.roots)
	snap.Stats.Policies = len(t.policies)
	snap.Stats.Attestations = len(t.attestations)

	for tenant, tenantState := range t.tenants {
		snap.TenantGenerations[tenant] = tenantState.generation
	}
	for _, root := range t.roots {
		snap.Roots = append(snap.Roots, root.view)
	}
	for _, policy := range t.policies {
		snap.Policies = append(snap.Policies, policy.view)
	}
	for _, attestation := range t.attestations {
		snap.Attestations = append(snap.Attestations, attestation)
	}

	sort.Slice(snap.Roots, func(i, j int) bool { return snap.Roots[i].ID < snap.Roots[j].ID })
	sort.Slice(snap.Policies, func(i, j int) bool {
		if snap.Policies[i].Tenant != snap.Policies[j].Tenant {
			return snap.Policies[i].Tenant < snap.Policies[j].Tenant
		}
		return snap.Policies[i].AAGUID < snap.Policies[j].AAGUID
	})
	sort.Slice(snap.Attestations, func(i, j int) bool {
		return snap.Attestations[i].ID < snap.Attestations[j].ID
	})

	return marshalTrustSnapshot(snap)
}

// Restore replaces the whole trust state with a snapshot.
func (t *AttestationTrust) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap trustSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validTrustConfig(snap.Config) {
		return ErrBadSnapshot
	}
	if !validStats(snap.Stats) {
		return ErrBadSnapshot
	}

	restoredRoots := make(map[string]*rootEntry, len(snap.Roots))
	for _, view := range snap.Roots {
		if view.ID == "" || view.Tenant == "" || view.Attestations < 0 {
			return ErrBadSnapshot
		}
		if view.State != RootActive && view.State != RootRevoked {
			return ErrBadSnapshot
		}
		if _, exists := restoredRoots[view.ID]; exists {
			return ErrBadSnapshot
		}
		restoredRoots[view.ID] = &rootEntry{view: view}
	}

	restoredTenants := make(map[string]*tenantEntry, len(snap.TenantGenerations))
	for tenant, generation := range snap.TenantGenerations {
		if tenant == "" || generation < 0 {
			return ErrBadSnapshot
		}
		restoredTenants[tenant] = &tenantEntry{generation: generation}
	}

	restoredPolicies := make(map[policyKey]*policyEntry, len(snap.Policies))
	for _, view := range snap.Policies {
		if view.AAGUID == "" || view.Tenant == "" || view.Generation < 0 {
			return ErrBadSnapshot
		}
		if view.State != PolicyActive && view.State != PolicyStale && view.State != PolicyRevoked {
			return ErrBadSnapshot
		}
		key := policyKey{AAGUID: view.AAGUID, Tenant: view.Tenant}
		if _, exists := restoredPolicies[key]; exists {
			return ErrBadSnapshot
		}

		tenantState := restoredTenants[view.Tenant]
		if tenantState == nil {
			tenantState = &tenantEntry{generation: view.Generation}
			restoredTenants[view.Tenant] = tenantState
		} else if view.Generation > tenantState.generation {
			return ErrBadSnapshot
		}

		restoredPolicies[key] = &policyEntry{view: view}
	}

	restoredAttestations := make(map[string]AttestationView, len(snap.Attestations))
	for _, view := range snap.Attestations {
		if view.ID == "" || view.Tenant == "" || view.AAGUID == "" || view.Root == "" {
			return ErrBadSnapshot
		}
		if view.ChainDepth <= 0 || view.Comparisons < 0 {
			return ErrBadSnapshot
		}
		if view.State != AttestationActive && view.State != AttestationRetired {
			return ErrBadSnapshot
		}
		if _, exists := restoredAttestations[view.ID]; exists {
			return ErrBadSnapshot
		}
		restoredAttestations[view.ID] = view
	}

	t.mu.Lock()
	t.cfg = snap.Config
	t.sequence = snap.Sequence
	t.roots = restoredRoots
	t.policies = restoredPolicies
	t.tenants = restoredTenants
	t.attestations = restoredAttestations
	t.stats = snap.Stats
	t.stats.Roots = len(t.roots)
	t.stats.Policies = len(t.policies)
	t.stats.Attestations = len(t.attestations)
	t.mu.Unlock()

	return nil
}

// Sequence reports the next logical sequence number.
func (t *AttestationTrust) Sequence() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sequence
}

func (t *AttestationTrust) tenantRootCountLocked(tenant string) int {
	count := 0
	for _, root := range t.roots {
		if root.view.Tenant == tenant {
			count++
		}
	}
	return count
}

// verifyChainLocked performs the only root-table lookup and the terminal node
// comparison for one submission. The ordered chain uses its final node as the
// declared root, so total chain length does not affect verification cost.
func (t *AttestationTrust) verifyChainLocked(rootID string, chain []string) (*rootEntry, int, int, error) {
	root, ok := t.roots[rootID]
	if !ok {
		return nil, 0, 0, ErrRootUnknown
	}
	if root.view.State != RootActive {
		return root, len(chain), 0, ErrRootRevoked
	}

	depth := len(chain)
	if depth == 0 {
		return root, depth, 0, ErrChainBroken
	}
	if depth > t.cfg.MaxChainDepth {
		return root, depth, 0, ErrChainTooDeep
	}

	const nodeComparisons = 1
	if chain[depth-1] != rootID {
		return root, depth, nodeComparisons, ErrChainBroken
	}
	return root, depth, nodeComparisons, nil
}

// trustSnapshot is the serialized form written by Snapshot.
type trustSnapshot struct {
	Config            TrustConfig       `json:"config"`
	Sequence          uint64            `json:"sequence"`
	TenantGenerations map[string]int    `json:"tenantGenerations"`
	Roots             []RootView        `json:"roots"`
	Policies          []PolicyView      `json:"policies"`
	Attestations      []AttestationView `json:"attestations"`
	Stats             TrustStats        `json:"stats"`
}

// marshalTrustSnapshot encodes a snapshot.
func marshalTrustSnapshot(snap trustSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validTrustConfig reports whether the bounds are usable.
func validTrustConfig(cfg TrustConfig) bool {
	return cfg.MaxRoots > 0 && cfg.MaxRootsPerTenant > 0 && cfg.MaxChainDepth > 0 &&
		cfg.MaxAAGUIDs > 0 && cfg.MaxAttestations > 0 && cfg.MaxComparisons > 0
}

func validStats(stats TrustStats) bool {
	return stats.Roots >= 0 && stats.Policies >= 0 && stats.Attestations >= 0 &&
		stats.Verifications >= 0 && stats.Rejections >= 0 && stats.Revocations >= 0 &&
		stats.Duplicates >= 0 && stats.Comparisons >= 0
}

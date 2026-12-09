package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path"
	"sort"
	"strings"
	"sync"
)

// Errors reported while inheriting, narrowing and restoring ruleset domains.
var (
	ErrInvalidRequest  = errors.New("invalid ruleset request")
	ErrInvalidPath     = errors.New("invalid path rule")
	ErrInvalidPort     = errors.New("invalid port rule")
	ErrWideningDenied  = errors.New("rule widens inherited permission")
	ErrDuplicateRule   = errors.New("duplicate rule")
	ErrDuplicateDomain = errors.New("duplicate domain")
	ErrUnknownDomain   = errors.New("unknown domain")
	ErrDomainPending   = errors.New("domain has not been applied")
	ErrDomainApplied   = errors.New("domain has already been applied")
	ErrDomainSealed    = errors.New("domain rules are sealed")
	ErrDomainLimit     = errors.New("domain count limit exceeded")
	ErrDepthLimit      = errors.New("domain depth limit exceeded")
	ErrRuleLimit       = errors.New("path rule limit exceeded")
	ErrPortLimit       = errors.New("port rule limit exceeded")
	ErrBadSnapshot     = errors.New("malformed ruleset snapshot")
	ErrChainClosed     = errors.New("ruleset chain is closed")
)

// RootDomainID is the identifier of the chain's baseline domain.
const RootDomainID = "root"

// PathAccess is a bit set of filesystem permissions granted by one path rule.
type PathAccess uint32

const (
	// PathRead allows reading a file or listing a directory.
	PathRead PathAccess = 1 << iota
	// PathWrite allows modifying file contents.
	PathWrite
	// PathExecute allows executing a file or traversing a directory.
	PathExecute
	// PathCreate allows creating files and directories.
	PathCreate
	// PathRemove allows removing files and directories.
	PathRemove
)

// PathAccessAll contains every filesystem permission bit.
const PathAccessAll = PathRead | PathWrite | PathExecute | PathCreate | PathRemove

// PortAccess is a bit set of TCP permissions granted by one port rule.
type PortAccess uint32

const (
	// PortBind allows binding a listening socket.
	PortBind PortAccess = 1 << iota
	// PortConnect allows connecting an outgoing socket.
	PortConnect
)

// PortAccessAll contains every TCP permission bit.
const PortAccessAll = PortBind | PortConnect

// DomainStage is the lifecycle stage of one inherited ruleset domain.
type DomainStage uint8

const (
	// DomainPending accepts narrowing rules but has no effective policy yet.
	DomainPending DomainStage = iota
	// DomainApplied has a committed effective policy.
	DomainApplied
	// DomainExec is an applied domain whose rules are frozen across exec.
	DomainExec
)

// PathRule narrows the access bits of one absolute path prefix.
type PathRule struct {
	Path   string
	Access PathAccess
}

// PortRule narrows the access bits of one inclusive TCP port interval.
type PortRule struct {
	Start  int
	End    int
	Access PortAccess
}

// ChainConfig bounds the chain and supplies the baseline root policy.
type ChainConfig struct {
	MaxDomains    int
	MaxDepth      int
	MaxRules      int
	MaxPortRules  int
	BaselinePaths []PathRule
	BaselinePorts []PortRule
}

// Domain is a read-only view of one ruleset domain.
type Domain struct {
	ID        string
	ParentID  string
	Depth     int
	Stage     DomainStage
	Paths     []PathRule
	Ports     []PortRule
	Sequence  uint64
	Inherited bool
}

// ChainStats reports domain, rule and rejection counters.
type ChainStats struct {
	Domains   int
	Applied   int
	Execs     int
	Forks     int
	Rules     int
	PortRules int
	Rejected  int
	Closed    bool
}

type domainRecord struct {
	id        string
	parentID  string
	depth     int
	stage     DomainStage
	paths     []PathRule
	ports     []PortRule
	sequence  uint64
	inherited bool
	pathFull  bool
	portFull  bool
}

// LandlockPortDomainChain owns one inherited ruleset domain tree.
type LandlockPortDomainChain struct {
	cfg      ChainConfig
	mu       sync.Mutex
	domains  map[string]*domainRecord
	sequence uint64
	stats    ChainStats
}

// NewLandlockPortDomainChain builds a chain and its baseline root domain.
func NewLandlockPortDomainChain(cfg ChainConfig) *LandlockPortDomainChain {
	normalized, err := normalizeConfig(cfg)
	invalidConfig := err != nil
	if err != nil {
		// The constructor has no error channel.  Fail closed instead of
		// turning a malformed baseline into an unrestricted policy.
		normalized = configWithDefaults(cfg)
		normalized.BaselinePaths = nil
		normalized.BaselinePorts = nil
	}

	c := &LandlockPortDomainChain{
		cfg:      normalized,
		domains:  make(map[string]*domainRecord),
		sequence: 1,
	}
	root := &domainRecord{
		id:       RootDomainID,
		depth:    0,
		stage:    DomainApplied,
		paths:    clonePathRules(normalized.BaselinePaths),
		ports:    clonePortRules(normalized.BaselinePorts),
		sequence: 1,
		pathFull: !invalidConfig && len(normalized.BaselinePaths) == 0,
		portFull: !invalidConfig && len(normalized.BaselinePorts) == 0,
	}
	c.domains[RootDomainID] = root
	c.recountStatsLocked()
	if invalidConfig {
		c.stats.Closed = true
	}
	return c
}

// Config returns the effective chain bounds.
func (c *LandlockPortDomainChain) Config() ChainConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneConfig(c.cfg)
}

// Root returns the baseline root domain.
func (c *LandlockPortDomainChain) Root() Domain {
	c.mu.Lock()
	defer c.mu.Unlock()
	root, ok := c.domains[RootDomainID]
	if !ok {
		return Domain{}
	}
	return c.viewLocked(root)
}

// Fork copies an applied or exec domain into a new pending child.
func (c *LandlockPortDomainChain) Fork(parentID, childID string) (Domain, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Closed {
		return Domain{}, c.rejectLocked(ErrChainClosed)
	}
	parent, ok := c.domains[parentID]
	if !ok {
		return Domain{}, c.rejectLocked(ErrUnknownDomain)
	}
	if parent.stage == DomainPending {
		return Domain{}, c.rejectLocked(ErrDomainPending)
	}
	if validateDomainID(childID) != nil {
		return Domain{}, c.rejectLocked(ErrInvalidRequest)
	}
	if _, exists := c.domains[childID]; exists {
		return Domain{}, c.rejectLocked(ErrDuplicateDomain)
	}

	depth := parent.depth + 1
	if depth > c.cfg.MaxDepth {
		return Domain{}, c.rejectLocked(ErrDepthLimit)
	}
	if len(c.domains) >= c.cfg.MaxDomains {
		return Domain{}, c.rejectLocked(ErrDomainLimit)
	}
	if c.sequence == ^uint64(0) {
		return Domain{}, c.rejectLocked(ErrInvalidRequest)
	}
	c.sequence++
	child := &domainRecord{
		id:        childID,
		parentID:  parentID,
		depth:     depth,
		stage:     DomainPending,
		paths:     clonePathRules(parent.paths),
		ports:     clonePortRules(parent.ports),
		sequence:  c.sequence,
		inherited: true,
		pathFull:  parent.pathFull,
		portFull:  parent.portFull,
	}
	c.domains[childID] = child
	c.recountStatsLocked()
	return c.viewLocked(child), nil
}

// AddPathRule narrows one absolute path prefix inside a pending domain.
func (c *LandlockPortDomainChain) AddPathRule(domainID, path string, access PathAccess) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Closed {
		return c.rejectLocked(ErrChainClosed)
	}
	d, ok := c.domains[domainID]
	if !ok {
		return c.rejectLocked(ErrUnknownDomain)
	}
	switch d.stage {
	case DomainApplied:
		return c.rejectLocked(ErrDomainApplied)
	case DomainExec:
		return c.rejectLocked(ErrDomainSealed)
	}
	if err := validatePath(path); err != nil {
		return c.rejectLocked(err)
	}
	if err := validatePathAccess(access); err != nil {
		return c.rejectLocked(err)
	}
	next, err := mergePathRulesInternal(d.paths, d.pathFull, []PathRule{{Path: path, Access: access}}, c.cfg.MaxRules)
	if err != nil {
		return c.rejectLocked(err)
	}
	d.paths = next
	c.recountStatsLocked()
	return nil
}

// AddPortRule narrows one inclusive TCP port interval inside a pending domain.
func (c *LandlockPortDomainChain) AddPortRule(domainID string, start, end int, access PortAccess) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Closed {
		return c.rejectLocked(ErrChainClosed)
	}
	d, ok := c.domains[domainID]
	if !ok {
		return c.rejectLocked(ErrUnknownDomain)
	}
	switch d.stage {
	case DomainApplied:
		return c.rejectLocked(ErrDomainApplied)
	case DomainExec:
		return c.rejectLocked(ErrDomainSealed)
	}
	next, err := mergePortRulesInternal(d.ports, d.portFull, PortRule{Start: start, End: end, Access: access}, c.cfg.MaxPortRules)
	if err != nil {
		return c.rejectLocked(err)
	}
	d.ports = next
	c.recountStatsLocked()
	return nil
}

// Apply commits a pending domain and linearizes concurrent submissions.
func (c *LandlockPortDomainChain) Apply(domainID string) (Domain, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Closed {
		return Domain{}, c.rejectLocked(ErrChainClosed)
	}
	d, ok := c.domains[domainID]
	if !ok {
		return Domain{}, c.rejectLocked(ErrUnknownDomain)
	}
	if d.stage != DomainPending {
		return Domain{}, c.rejectLocked(ErrDomainApplied)
	}
	d.stage = DomainApplied
	c.recountStatsLocked()
	return c.viewLocked(d), nil
}

// Exec freezes an applied domain while preserving inheritance for children.
func (c *LandlockPortDomainChain) Exec(domainID string) (Domain, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Closed {
		return Domain{}, c.rejectLocked(ErrChainClosed)
	}
	d, ok := c.domains[domainID]
	if !ok {
		return Domain{}, c.rejectLocked(ErrUnknownDomain)
	}
	switch d.stage {
	case DomainPending:
		return Domain{}, c.rejectLocked(ErrDomainPending)
	case DomainExec:
		return Domain{}, c.rejectLocked(ErrDomainApplied)
	}
	d.stage = DomainExec
	c.recountStatsLocked()
	return c.viewLocked(d), nil
}

// EffectivePath resolves the most specific path rule of a committed domain.
func (c *LandlockPortDomainChain) EffectivePath(domainID, path string) (PathAccess, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.domains[domainID]
	if !ok {
		return 0, ErrUnknownDomain
	}
	if d.stage == DomainPending {
		return 0, ErrDomainPending
	}
	if err := validatePath(path); err != nil {
		return 0, err
	}
	return pathAccessAt(d.paths, d.pathFull, path), nil
}

// EffectivePort resolves the port interval rule of a committed domain.
func (c *LandlockPortDomainChain) EffectivePort(domainID string, port int) (PortAccess, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.domains[domainID]
	if !ok {
		return 0, ErrUnknownDomain
	}
	if d.stage == DomainPending {
		return 0, ErrDomainPending
	}
	if port < 1 || port > 65535 {
		return 0, ErrInvalidPort
	}
	return portAccessAt(d.ports, d.portFull, port), nil
}

// Domain returns one domain by identifier.
func (c *LandlockPortDomainChain) Domain(id string) (Domain, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	d, ok := c.domains[id]
	if !ok {
		return Domain{}, false
	}
	return c.viewLocked(d), true
}

// Domains returns all domains in deterministic order.
func (c *LandlockPortDomainChain) Domains() []Domain {
	c.mu.Lock()
	defer c.mu.Unlock()
	records := c.recordsInOrderLocked()
	out := make([]Domain, 0, len(records))
	for _, d := range records {
		out = append(out, c.viewLocked(d))
	}
	return out
}

// Stats reports domain, rule and rejection counters.
func (c *LandlockPortDomainChain) Stats() ChainStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.recountStatsLocked()
	return c.stats
}

// Snapshot exports the whole domain chain, including pending domains.
func (c *LandlockPortDomainChain) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Closed {
		return nil, ErrChainClosed
	}
	c.recountStatsLocked()
	records := c.recordsInOrderLocked()
	snap := chainSnapshot{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Config:   cloneConfig(c.cfg),
		Domains:  make([]snapshotDomain, 0, len(records)),
		Sequence: c.sequence,
		Stats:    c.stats,
	}
	for _, d := range records {
		snap.Domains = append(snap.Domains, snapshotDomain{
			ID:        d.id,
			ParentID:  d.parentID,
			Depth:     d.depth,
			Stage:     d.stage,
			Paths:     clonePathRules(d.paths),
			Ports:     clonePortRules(d.ports),
			Sequence:  d.sequence,
			Inherited: d.inherited,
			PathFull:  d.pathFull,
			PortFull:  d.portFull,
		})
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore atomically replaces the whole chain from a snapshot.
func (c *LandlockPortDomainChain) Restore(data []byte) error {
	snap, err := decodeChainSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Closed {
		return ErrChainClosed
	}
	if snap.Format != snapshotFormat || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	cfg, err := normalizeConfig(snap.Config)
	if err != nil || !sameConfig(cfg, c.cfg) || !sameRawConfig(snap.Config, cfg) {
		return ErrBadSnapshot
	}
	records, sequence, stats, err := buildRestoredChain(snap, cfg)
	if err != nil {
		return ErrBadSnapshot
	}

	c.cfg = cfg
	c.domains = records
	c.sequence = sequence
	c.stats = stats
	return nil
}

// Close closes the chain and rejects further mutations.
func (c *LandlockPortDomainChain) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats.Closed {
		return ErrChainClosed
	}
	c.stats.Closed = true
	return nil
}

// MergePathRules merges narrowing path rules into a baseline rule list.
func MergePathRules(base, extra []PathRule) ([]PathRule, error) {
	full := len(base) == 0
	return mergePathRulesInternal(base, full, extra, 0)
}

// MergePortRules merges narrowing port intervals into a baseline interval list.
func MergePortRules(base, extra []PortRule) ([]PortRule, error) {
	full := len(base) == 0
	rules, err := normalizePortRules(base)
	if err != nil {
		return nil, err
	}
	for _, addition := range extra {
		rules, err = mergePortRulesInternal(rules, full, addition, 0)
		if err != nil {
			return nil, err
		}
	}
	return rules, nil
}

const (
	snapshotFormat  = "landlock-port-domain-chain"
	snapshotVersion = 1
	maxSnapshotSize = 64 << 20
)

type chainSnapshot struct {
	Format   string           `json:"format"`
	Version  int              `json:"version"`
	Config   ChainConfig      `json:"config"`
	Domains  []snapshotDomain `json:"domains"`
	Sequence uint64           `json:"sequence"`
	Stats    ChainStats       `json:"stats"`
}

type snapshotDomain struct {
	ID        string      `json:"id"`
	ParentID  string      `json:"parent_id"`
	Depth     int         `json:"depth"`
	Stage     DomainStage `json:"stage"`
	Paths     []PathRule  `json:"paths"`
	Ports     []PortRule  `json:"ports"`
	Sequence  uint64      `json:"sequence"`
	Inherited bool        `json:"inherited"`
	PathFull  bool        `json:"path_full"`
	PortFull  bool        `json:"port_full"`
}

func configWithDefaults(cfg ChainConfig) ChainConfig {
	if cfg.MaxDomains <= 0 {
		cfg.MaxDomains = 32
	}
	if cfg.MaxDepth <= 0 {
		cfg.MaxDepth = 8
	}
	if cfg.MaxRules <= 0 {
		cfg.MaxRules = 16
	}
	if cfg.MaxPortRules <= 0 {
		cfg.MaxPortRules = 16
	}
	return cfg
}

func normalizeConfig(cfg ChainConfig) (ChainConfig, error) {
	cfg = configWithDefaults(cfg)
	paths, err := normalizePathRules(cfg.BaselinePaths)
	if err != nil {
		return cfg, err
	}
	ports, err := normalizePortRules(cfg.BaselinePorts)
	if err != nil {
		return cfg, err
	}
	if len(paths) > cfg.MaxRules {
		return cfg, ErrRuleLimit
	}
	if len(ports) > cfg.MaxPortRules {
		return cfg, ErrPortLimit
	}
	cfg.BaselinePaths = paths
	cfg.BaselinePorts = ports
	return cfg, nil
}

func cloneConfig(cfg ChainConfig) ChainConfig {
	cfg.BaselinePaths = clonePathRules(cfg.BaselinePaths)
	cfg.BaselinePorts = clonePortRules(cfg.BaselinePorts)
	return cfg
}

func sameConfig(a, b ChainConfig) bool {
	return a.MaxDomains == b.MaxDomains &&
		a.MaxDepth == b.MaxDepth &&
		a.MaxRules == b.MaxRules &&
		a.MaxPortRules == b.MaxPortRules &&
		pathRulesEqual(a.BaselinePaths, b.BaselinePaths) &&
		portRulesEqual(a.BaselinePorts, b.BaselinePorts)
}

func sameRawConfig(raw, normalized ChainConfig) bool {
	return raw.MaxDomains == normalized.MaxDomains &&
		raw.MaxDepth == normalized.MaxDepth &&
		raw.MaxRules == normalized.MaxRules &&
		raw.MaxPortRules == normalized.MaxPortRules &&
		pathRulesEqual(raw.BaselinePaths, normalized.BaselinePaths) &&
		portRulesEqual(raw.BaselinePorts, normalized.BaselinePorts)
}

func clonePathRules(rules []PathRule) []PathRule {
	out := make([]PathRule, len(rules))
	copy(out, rules)
	return out
}

func clonePortRules(rules []PortRule) []PortRule {
	out := make([]PortRule, len(rules))
	copy(out, rules)
	return out
}

func pathRulesEqual(a, b []PathRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func portRulesEqual(a, b []PortRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (c *LandlockPortDomainChain) rejectLocked(err error) error {
	c.stats.Rejected++
	return err
}

func (c *LandlockPortDomainChain) recountStatsLocked() {
	stats := ChainStats{Rejected: c.stats.Rejected, Closed: c.stats.Closed}
	stats.Domains = len(c.domains)
	for id, d := range c.domains {
		if id != RootDomainID {
			stats.Forks++
		}
		switch d.stage {
		case DomainApplied:
			stats.Applied++
		case DomainExec:
			stats.Applied++
			stats.Execs++
		}
		stats.Rules += len(d.paths)
		stats.PortRules += len(d.ports)
	}
	c.stats = stats
}

func (c *LandlockPortDomainChain) recordsInOrderLocked() []*domainRecord {
	records := make([]*domainRecord, 0, len(c.domains))
	for _, d := range c.domains {
		records = append(records, d)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].sequence != records[j].sequence {
			return records[i].sequence < records[j].sequence
		}
		return records[i].id < records[j].id
	})
	return records
}

func (c *LandlockPortDomainChain) viewLocked(d *domainRecord) Domain {
	return Domain{
		ID:        d.id,
		ParentID:  d.parentID,
		Depth:     d.depth,
		Stage:     d.stage,
		Paths:     clonePathRules(d.paths),
		Ports:     clonePortRules(d.ports),
		Sequence:  d.sequence,
		Inherited: d.inherited,
	}
}

func validateDomainID(id string) error {
	if id == "" || strings.TrimSpace(id) == "" {
		return ErrInvalidRequest
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return ErrInvalidRequest
		}
	}
	return nil
}

func validatePath(p string) error {
	if p == "" || !strings.HasPrefix(p, "/") || len(p) > 4096 {
		return ErrInvalidPath
	}
	if p == "/" {
		return nil
	}
	if path.Clean(p) != p {
		return ErrInvalidPath
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return ErrInvalidPath
		}
	}
	return nil
}

func validatePathAccess(access PathAccess) error {
	if access == 0 || access&^PathAccessAll != 0 {
		return ErrInvalidRequest
	}
	return nil
}

func validatePortRange(start, end int) error {
	if start < 1 || start > 65535 || end < 1 || end > 65535 || start > end {
		return ErrInvalidPort
	}
	return nil
}

func validatePortAccess(access PortAccess) error {
	if access == 0 || access&^PortAccessAll != 0 {
		return ErrInvalidRequest
	}
	return nil
}

func pathMatchesPrefix(candidate, prefix string) bool {
	if prefix == "/" {
		return true
	}
	return candidate == prefix || strings.HasPrefix(candidate, prefix+"/")
}

func pathAccessAt(rules []PathRule, full bool, candidate string) PathAccess {
	bestLen := -1
	var access PathAccess
	for _, r := range rules {
		if pathMatchesPrefix(candidate, r.Path) && len(r.Path) > bestLen {
			bestLen = len(r.Path)
			access = r.Access
		}
	}
	if bestLen >= 0 {
		return access
	}
	if full {
		return PathAccessAll
	}
	return 0
}

func portAccessAt(rules []PortRule, full bool, port int) PortAccess {
	for _, r := range rules {
		if port >= r.Start && port <= r.End {
			return r.Access
		}
	}
	if full {
		return PortAccessAll
	}
	return 0
}

func normalizePathRules(rules []PathRule) ([]PathRule, error) {
	byPath := make(map[string]PathAccess, len(rules))
	for _, r := range rules {
		if err := validatePath(r.Path); err != nil {
			return nil, err
		}
		if err := validatePathAccess(r.Access); err != nil {
			return nil, err
		}
		if _, exists := byPath[r.Path]; exists {
			return nil, ErrDuplicateRule
		}
		byPath[r.Path] = r.Access
	}
	paths := make([]string, 0, len(byPath))
	for p := range byPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]PathRule, 0, len(paths))
	for _, p := range paths {
		out = append(out, PathRule{Path: p, Access: byPath[p]})
	}
	return out, nil
}

func normalizePortRules(rules []PortRule) ([]PortRule, error) {
	seen := make(map[[2]int]struct{}, len(rules))
	for _, r := range rules {
		if err := validatePortRange(r.Start, r.End); err != nil {
			return nil, err
		}
		if err := validatePortAccess(r.Access); err != nil {
			return nil, err
		}
		key := [2]int{r.Start, r.End}
		if _, exists := seen[key]; exists {
			return nil, ErrDuplicateRule
		}
		seen[key] = struct{}{}
	}
	if len(rules) == 0 {
		return []PortRule{}, nil
	}

	boundarySet := make(map[int]struct{}, len(rules)*2)
	for _, r := range rules {
		boundarySet[r.Start] = struct{}{}
		boundarySet[r.End+1] = struct{}{}
	}
	boundaries := make([]int, 0, len(boundarySet))
	for p := range boundarySet {
		boundaries = append(boundaries, p)
	}
	sort.Ints(boundaries)

	out := make([]PortRule, 0, len(rules))
	for i := 0; i+1 < len(boundaries); i++ {
		start, end := boundaries[i], boundaries[i+1]-1
		covered := false
		var access PortAccess
		for _, r := range rules {
			if r.Start <= start && end <= r.End {
				if !covered {
					access = r.Access
					covered = true
				} else {
					access &= r.Access
				}
			}
		}
		if !covered {
			continue
		}
		if access == 0 {
			return nil, ErrInvalidRequest
		}
		out = appendPortSegment(out, start, end, access)
	}
	return out, nil
}

func appendPortSegment(rules []PortRule, start, end int, access PortAccess) []PortRule {
	if len(rules) > 0 {
		last := &rules[len(rules)-1]
		if last.End+1 == start && last.Access == access {
			last.End = end
			return rules
		}
	}
	return append(rules, PortRule{Start: start, End: end, Access: access})
}

func mergePathRulesInternal(base []PathRule, full bool, extra []PathRule, maxRules int) ([]PathRule, error) {
	rules, err := normalizePathRules(base)
	if err != nil {
		return nil, err
	}
	for _, addition := range extra {
		if err := validatePath(addition.Path); err != nil {
			return nil, err
		}
		if err := validatePathAccess(addition.Access); err != nil {
			return nil, err
		}
		index := -1
		for i := range rules {
			if rules[i].Path == addition.Path {
				index = i
				break
			}
		}
		if index >= 0 {
			if rules[index].Access == addition.Access {
				return nil, ErrDuplicateRule
			}
			if addition.Access&^rules[index].Access != 0 {
				return nil, ErrWideningDenied
			}
			rules[index].Access = addition.Access
			continue
		}
		current := pathAccessAt(rules, full, addition.Path)
		if addition.Access&^current != 0 {
			return nil, ErrWideningDenied
		}
		rules = append(rules, PathRule{Path: addition.Path, Access: addition.Access})
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].Path < rules[j].Path })
	if maxRules > 0 && len(rules) > maxRules {
		return nil, ErrRuleLimit
	}
	return rules, nil
}

func mergePortRulesInternal(base []PortRule, full bool, addition PortRule, maxPortRules int) ([]PortRule, error) {
	rules, err := normalizePortRules(base)
	if err != nil {
		return nil, err
	}
	if err := validatePortRange(addition.Start, addition.End); err != nil {
		return nil, err
	}
	if err := validatePortAccess(addition.Access); err != nil {
		return nil, err
	}
	for _, r := range rules {
		if r.Start == addition.Start && r.End == addition.End && r.Access == addition.Access {
			return nil, ErrDuplicateRule
		}
	}

	boundarySet := map[int]struct{}{
		addition.Start:   {},
		addition.End + 1: {},
	}
	for _, r := range rules {
		if r.Start >= addition.Start && r.Start <= addition.End {
			boundarySet[r.Start] = struct{}{}
		}
		if r.End+1 >= addition.Start && r.End+1 <= addition.End+1 {
			boundarySet[r.End+1] = struct{}{}
		}
	}
	boundaries := make([]int, 0, len(boundarySet))
	for p := range boundarySet {
		boundaries = append(boundaries, p)
	}
	sort.Ints(boundaries)
	for i := 0; i+1 < len(boundaries); i++ {
		start, end := boundaries[i], boundaries[i+1]-1
		if end < addition.Start || start > addition.End {
			continue
		}
		current := portAccessAt(rules, full, start)
		if addition.Access&^current != 0 {
			return nil, ErrWideningDenied
		}
	}

	allBoundaries := make(map[int]struct{}, len(boundaries)+len(rules)*2)
	allBoundaries[addition.Start] = struct{}{}
	allBoundaries[addition.End+1] = struct{}{}
	for _, r := range rules {
		allBoundaries[r.Start] = struct{}{}
		allBoundaries[r.End+1] = struct{}{}
	}
	points := make([]int, 0, len(allBoundaries))
	for p := range allBoundaries {
		points = append(points, p)
	}
	sort.Ints(points)

	next := make([]PortRule, 0, len(rules)+2)
	for i := 0; i+1 < len(points); i++ {
		start, end := points[i], points[i+1]-1
		access := portAccessAt(rules, full, start)
		if start >= addition.Start && end <= addition.End {
			access = addition.Access
		}
		if access == 0 {
			continue
		}
		if full && access == PortAccessAll {
			continue
		}
		next = appendPortSegment(next, start, end, access)
	}
	if maxPortRules > 0 && len(next) > maxPortRules {
		return nil, ErrPortLimit
	}
	return next, nil
}

func decodeChainSnapshot(data []byte) (*chainSnapshot, error) {
	if len(data) == 0 || len(data) > maxSnapshotSize {
		return nil, ErrBadSnapshot
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var snap chainSnapshot
	if err := dec.Decode(&snap); err != nil {
		return nil, ErrBadSnapshot
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	return &snap, nil
}

func buildRestoredChain(snap *chainSnapshot, cfg ChainConfig) (map[string]*domainRecord, uint64, ChainStats, error) {
	length := uint64(len(snap.Domains))
	if length == 0 || length > uint64(cfg.MaxDomains) {
		return nil, 0, ChainStats{}, ErrBadSnapshot
	}
	records := make(map[string]*domainRecord, len(snap.Domains))
	for _, source := range snap.Domains {
		if validateDomainID(source.ID) != nil {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		if _, exists := records[source.ID]; exists {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		if source.Stage != DomainPending && source.Stage != DomainApplied && source.Stage != DomainExec {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		paths, err := normalizePathRules(source.Paths)
		if err != nil || !pathRulesEqual(source.Paths, paths) || len(paths) > cfg.MaxRules {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		ports, err := normalizePortRules(source.Ports)
		if err != nil || !portRulesEqual(source.Ports, ports) || len(ports) > cfg.MaxPortRules {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		if source.Depth < 0 || source.Depth > cfg.MaxDepth || source.Sequence == 0 {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		records[source.ID] = &domainRecord{
			id:        source.ID,
			parentID:  source.ParentID,
			depth:     source.Depth,
			stage:     source.Stage,
			paths:     paths,
			ports:     ports,
			sequence:  source.Sequence,
			inherited: source.Inherited,
			pathFull:  source.PathFull,
			portFull:  source.PortFull,
		}
	}

	root, ok := records[RootDomainID]
	if !ok || root.parentID != "" || root.depth != 0 || root.stage != DomainApplied ||
		root.inherited || root.sequence != 1 {
		return nil, 0, ChainStats{}, ErrBadSnapshot
	}
	wantPathFull := len(cfg.BaselinePaths) == 0
	wantPortFull := len(cfg.BaselinePorts) == 0
	if root.pathFull != wantPathFull || root.portFull != wantPortFull ||
		!pathRulesEqual(root.paths, cfg.BaselinePaths) || !portRulesEqual(root.ports, cfg.BaselinePorts) {
		return nil, 0, ChainStats{}, ErrBadSnapshot
	}

	for id, d := range records {
		if id == RootDomainID {
			continue
		}
		if !d.inherited || d.parentID == "" || d.depth < 1 {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		parent, exists := records[d.parentID]
		if !exists || parent == d || parent.stage == DomainPending || parent.depth+1 != d.depth ||
			parent.sequence >= d.sequence {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		if !pathPolicyContained(parent, d) || !portPolicyContained(parent, d) {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
	}

	sequenceSet := make(map[uint64]struct{}, len(records))
	var pathCount, portCount int
	for _, d := range records {
		if d.sequence > length {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		if _, exists := sequenceSet[d.sequence]; exists {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
		sequenceSet[d.sequence] = struct{}{}
		pathCount += len(d.paths)
		portCount += len(d.ports)
	}
	for i := uint64(1); i <= length; i++ {
		if _, exists := sequenceSet[i]; !exists {
			return nil, 0, ChainStats{}, ErrBadSnapshot
		}
	}
	if snap.Sequence != length {
		return nil, 0, ChainStats{}, ErrBadSnapshot
	}

	stats := snap.Stats
	if stats.Closed || stats.Rejected < 0 || stats.Domains != int(length) ||
		stats.Forks != int(length)-1 || stats.Rules != pathCount || stats.PortRules != portCount {
		return nil, 0, ChainStats{}, ErrBadSnapshot
	}
	applied, execs := 0, 0
	for _, d := range records {
		switch d.stage {
		case DomainApplied:
			applied++
		case DomainExec:
			applied++
			execs++
		}
	}
	if stats.Applied != applied || stats.Execs != execs {
		return nil, 0, ChainStats{}, ErrBadSnapshot
	}
	return records, length, stats, nil
}

func pathPolicyContained(parent, child *domainRecord) bool {
	if child.pathFull && !parent.pathFull {
		return false
	}
	for _, p := range parent.paths {
		childAccess := pathAccessAt(child.paths, child.pathFull, p.Path)
		if childAccess&^p.Access != 0 {
			return false
		}
	}
	for _, r := range child.paths {
		parentAccess := pathAccessAt(parent.paths, parent.pathFull, r.Path)
		if r.Access&^parentAccess != 0 {
			return false
		}
	}
	return true
}

func portPolicyContained(parent, child *domainRecord) bool {
	boundarySet := map[int]struct{}{1: {}, 65536: {}}
	for _, r := range parent.ports {
		boundarySet[r.Start] = struct{}{}
		boundarySet[r.End+1] = struct{}{}
	}
	for _, r := range child.ports {
		boundarySet[r.Start] = struct{}{}
		boundarySet[r.End+1] = struct{}{}
	}
	points := make([]int, 0, len(boundarySet))
	for p := range boundarySet {
		points = append(points, p)
	}
	sort.Ints(points)
	for i := 0; i+1 < len(points); i++ {
		start := points[i]
		childAccess := portAccessAt(child.ports, child.portFull, start)
		parentAccess := portAccessAt(parent.ports, parent.portFull, start)
		if childAccess&^parentAccess != 0 {
			return false
		}
	}
	return true
}

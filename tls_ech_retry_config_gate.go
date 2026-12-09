package task

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while parsing ECH configuration lists, binding public names
// to outer server names, rotating generations, validating retry configuration
// and restoring snapshots.
var (
	ErrInvalidConfig       = errors.New("invalid ech gate configuration")
	ErrInvalidGeneration   = errors.New("invalid configuration generation")
	ErrGenerationRollback  = errors.New("configuration generation rollback")
	ErrDuplicateGeneration = errors.New("configuration generation already installed")
	ErrEmptyConfigList     = errors.New("empty ech configuration list")
	ErrMalformedConfigList = errors.New("malformed ech configuration list")
	ErrConfigListLimit     = errors.New("ech configuration entry limit exceeded")
	ErrDuplicateConfigID   = errors.New("duplicate ech configuration identifier")
	ErrDuplicatePublicName = errors.New("duplicate ech public name")
	ErrInvalidPublicName   = errors.New("invalid ech public name")
	ErrNoConfig            = errors.New("no ech configuration installed")
	ErrNoVersion           = errors.New("no offered ech version available")
	ErrOuterSNIMismatch    = errors.New("ech public name does not match outer server name")
	ErrRetryWindow         = errors.New("retry configuration validity window rejected")
	ErrRetryLimit          = errors.New("retry configuration entry limit exceeded")
	ErrRetryGeneration     = errors.New("retry configuration generation rejected")
	ErrDowngrade           = errors.New("ech version downgrade rejected")
	ErrNoRetryConfig       = errors.New("no cached retry configuration")
	ErrRetryExpired        = errors.New("cached retry configuration expired")
	ErrBadSnapshot         = errors.New("malformed snapshot")
)

// TLSECHConfig carries the strict entry bounds, public name byte limit and
// maximum retry validity window enforced by the gate. Every field must be
// positive, MaxPublicNameLen must not exceed 255, and MaxRetryLifetime must be
// a positive duration.
type TLSECHConfig struct {
	MaxConfigEntries int
	MaxRetryEntries  int
	MaxPublicNameLen int
	MaxRetryLifetime time.Duration
}

// ECHConfig is one decoded ECH configuration entry. PublicName is the name the
// peer must place in the outer server name indication.
type ECHConfig struct {
	Version       uint16
	ConfigID      uint8
	MaxNameLength uint8
	PublicName    string
	PublicKey     []byte
	CipherSuites  []uint16
}

// RetryConfigs is a server supplied retry configuration list together with the
// generation that produced it and the instant after which it must not be used.
type RetryConfigs struct {
	Generation int
	ValidUntil time.Time
	Data       []byte
}

// RetryCacheEntry is the retry configuration cached for one outer server name.
type RetryCacheEntry struct {
	OuterSNI   string
	Generation int
	Configs    []ECHConfig
	CachedAt   time.Time
	ValidUntil time.Time
}

// ECHSelection reports the configuration chosen for one outer server name.
// Retry is true when the entry came from the cached retry configuration.
type ECHSelection struct {
	Version    uint16
	ConfigID   uint8
	PublicName string
	OuterSNI   string
	Generation int
	Retry      bool
	ExpiresAt  time.Time
}

// ECHStats reports the counters kept by the gate. Installed counts successful
// installs, Rotated counts installs performed above an existing generation,
// Selected counts successful selections, RetryStored counts accepted retry
// lists, RetryHits counts successful retry uses, Revoked counts successful
// revocations and Rejected counts rejected install, selection and retry
// operations. A failed restore leaves every counter unchanged.
type ECHStats struct {
	Installed   int
	Rotated     int
	Selected    int
	RetryStored int
	RetryHits   int
	Rejected    int
	Revoked     int
}

const (
	snapshotFormat   = "gsb/batch68-go-safety-auth-11/tls-ech-retry-gate"
	snapshotVersion  = 1
	snapshotChecksum = 64
)

// decisionKey is the generation scoped key for cached selection decisions.
// The offered component is the exact big endian encoding of the offered
// version sequence so different offer sets never alias.
type decisionKey struct {
	generation int
	outerSNI   string
	offered    string
}

type configPairKey struct {
	version uint16
	name    string
}

// snapshotEnvelope wraps the canonical JSON state batch with a SHA-256
// checksum over the raw payload bytes.
type snapshotEnvelope struct {
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// snapshotState is the whole gate state exported by Snapshot and validated
// before Restore swaps it in.
type snapshotState struct {
	Format        string                     `json:"format"`
	FormatVersion int                        `json:"format_version"`
	Now           time.Time                  `json:"now"`
	Generation    int                        `json:"generation"`
	Lists         map[int][]ECHConfig        `json:"lists"`
	Retries       map[string]RetryCacheEntry `json:"retries"`
	Stats         ECHStats                   `json:"stats"`
}

// TLSECHRetryConfigGate tracks installed ECH configuration generations, the
// exact public name to outer name binding, the per-name retry cache and the
// configuration history needed for snapshots.
type TLSECHRetryConfigGate struct {
	cfg        TLSECHConfig
	mu         sync.Mutex
	now        time.Time
	generation int
	lists      map[int][]ECHConfig
	retries    map[string]RetryCacheEntry
	stats      ECHStats
	decisions  map[decisionKey]ECHSelection
}

// NewTLSECHRetryConfigGate builds an empty gate. Zero or negative entry
// bounds, a non-positive lifetime, or a public name limit outside 1..255 are
// reported as ErrInvalidConfig.
func NewTLSECHRetryConfigGate(cfg TLSECHConfig) (*TLSECHRetryConfigGate, error) {
	if cfg.MaxConfigEntries <= 0 ||
		cfg.MaxRetryEntries <= 0 ||
		cfg.MaxPublicNameLen <= 0 ||
		cfg.MaxPublicNameLen > 255 ||
		cfg.MaxRetryLifetime <= 0 {
		return nil, ErrInvalidConfig
	}
	return &TLSECHRetryConfigGate{
		cfg:       cfg,
		lists:     make(map[int][]ECHConfig),
		retries:   make(map[string]RetryCacheEntry),
		decisions: make(map[decisionKey]ECHSelection),
	}, nil
}

// validateDottedName enforces the strict lowercase dotted label grammar:
// non-empty labels composed of lowercase letters, digits and hyphens, with no
// leading or trailing dot.
func validateDottedName(name string) error {
	if name == "" || len(name) > 255 {
		return ErrInvalidPublicName
	}
	if name[0] == '.' || name[len(name)-1] == '.' {
		return ErrInvalidPublicName
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" {
			return ErrInvalidPublicName
		}
		for i := 0; i < len(label); i++ {
			ch := label[i]
			if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' {
				continue
			}
			return ErrInvalidPublicName
		}
	}
	return nil
}

// validateOuterName applies the dotted grammar and the gate configured byte
// limit to a requested outer server name.
func validateOuterName(name string, maxLen int) error {
	if err := validateDottedName(name); err != nil {
		return err
	}
	if len(name) > maxLen {
		return ErrInvalidPublicName
	}
	return nil
}

func cloneConfigs(in []ECHConfig) []ECHConfig {
	if in == nil {
		return nil
	}
	out := make([]ECHConfig, len(in))
	for i, entry := range in {
		entry.PublicKey = append([]byte(nil), entry.PublicKey...)
		entry.CipherSuites = append([]uint16(nil), entry.CipherSuites...)
		out[i] = entry
	}
	return out
}

func encodeVersions(versions []uint16) string {
	buf := make([]byte, 0, 2*len(versions))
	for _, version := range versions {
		buf = append(buf, byte(version>>8), byte(version))
	}
	return hex.EncodeToString(buf)
}

func versionSet(versions []uint16) map[uint16]struct{} {
	set := make(map[uint16]struct{}, len(versions))
	for _, version := range versions {
		set[version] = struct{}{}
	}
	return set
}

// parseECHEntryBody decodes one entry body. Every length is bounds checked and
// the body must be consumed exactly, so truncation and trailing bytes are both
// malformed.
func parseECHEntryBody(version uint16, body []byte) (ECHConfig, error) {
	if len(body) < 3 {
		return ECHConfig{}, ErrMalformedConfigList
	}
	configID := body[0]
	maxNameLength := body[1]
	nameLength := int(body[2])
	pos := 3
	if pos+nameLength > len(body) {
		return ECHConfig{}, ErrMalformedConfigList
	}
	publicName := string(body[pos : pos+nameLength])
	pos += nameLength
	if err := validateDottedName(publicName); err != nil {
		return ECHConfig{}, err
	}
	if pos+2 > len(body) {
		return ECHConfig{}, ErrMalformedConfigList
	}
	keyLength := int(binary.BigEndian.Uint16(body[pos : pos+2]))
	pos += 2
	if keyLength == 0 || pos+keyLength > len(body) {
		return ECHConfig{}, ErrMalformedConfigList
	}
	publicKey := append([]byte(nil), body[pos:pos+keyLength]...)
	pos += keyLength
	if pos+1 > len(body) {
		return ECHConfig{}, ErrMalformedConfigList
	}
	suiteCount := int(body[pos])
	pos++
	if suiteCount == 0 || pos+2*suiteCount > len(body) {
		return ECHConfig{}, ErrMalformedConfigList
	}
	cipherSuites := make([]uint16, suiteCount)
	for i := range cipherSuites {
		cipherSuites[i] = binary.BigEndian.Uint16(body[pos : pos+2])
		pos += 2
	}
	if pos != len(body) {
		return ECHConfig{}, ErrMalformedConfigList
	}
	return ECHConfig{
		Version:       version,
		ConfigID:      configID,
		MaxNameLength: maxNameLength,
		PublicName:    publicName,
		PublicKey:     publicKey,
		CipherSuites:  cipherSuites,
	}, nil
}

// ParseECHConfigList decodes a length prefixed ECHConfigList. The wire form is
// a big endian uint16 total length followed by entries; each entry carries a
// big endian uint16 version, a big endian uint16 body length and a body made of
// config id, maximum name length, public name length and bytes, public key
// length and bytes, cipher suite count and suite values.
//
// Empty input is ErrEmptyConfigList, maxEntries must be positive, any
// truncation or trailing bytes are ErrMalformedConfigList, more entries than
// maxEntries is ErrConfigListLimit, repeated config identifiers are
// ErrDuplicateConfigID, repeated version plus public name pairs are
// ErrDuplicatePublicName, malformed names are ErrInvalidPublicName and missing
// keys or suites are ErrMalformedConfigList. Public names use lowercase dotted
// labels: uppercase letters, leading or trailing dots and empty labels are
// invalid.
func ParseECHConfigList(data []byte, maxEntries int) ([]ECHConfig, error) {
	if maxEntries <= 0 {
		return nil, ErrInvalidConfig
	}
	if len(data) == 0 {
		return nil, ErrEmptyConfigList
	}
	if len(data) < 2 {
		return nil, ErrMalformedConfigList
	}
	payloadLength := int(binary.BigEndian.Uint16(data[0:2]))
	if len(data) != 2+payloadLength {
		return nil, ErrMalformedConfigList
	}
	payload := data[2:]
	if payloadLength == 0 {
		return nil, ErrEmptyConfigList
	}
	configs := make([]ECHConfig, 0, min(maxEntries, payloadLength))
	seenConfigIDs := make(map[uint8]struct{})
	seenNamePairs := make(map[configPairKey]struct{})
	offset := 0
	for offset < len(payload) {
		if len(payload)-offset < 4 {
			return nil, ErrMalformedConfigList
		}
		version := binary.BigEndian.Uint16(payload[offset : offset+2])
		bodyLength := int(binary.BigEndian.Uint16(payload[offset+2 : offset+4]))
		offset += 4
		if bodyLength == 0 || offset+bodyLength > len(payload) {
			return nil, ErrMalformedConfigList
		}
		entry, err := parseECHEntryBody(version, payload[offset:offset+bodyLength])
		if err != nil {
			return nil, err
		}
		offset += bodyLength
		configs = append(configs, entry)
		if len(configs) > maxEntries {
			return nil, ErrConfigListLimit
		}
		if _, duplicate := seenConfigIDs[entry.ConfigID]; duplicate {
			return nil, ErrDuplicateConfigID
		}
		seenConfigIDs[entry.ConfigID] = struct{}{}
		pair := configPairKey{version: entry.Version, name: entry.PublicName}
		if _, duplicate := seenNamePairs[pair]; duplicate {
			return nil, ErrDuplicatePublicName
		}
		seenNamePairs[pair] = struct{}{}
	}
	if offset != len(payload) {
		return nil, ErrMalformedConfigList
	}
	return configs, nil
}

// Config returns the limits the gate was built with.
func (g *TLSECHRetryConfigGate) Config() TLSECHConfig {
	return g.cfg
}

// SetNow moves the gate clock used for retry expiry and cache timestamps.
func (g *TLSECHRetryConfigGate) SetNow(now time.Time) {
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
}

// CurrentGeneration returns the highest installed configuration generation, or
// zero when no configuration list has been installed.
func (g *TLSECHRetryConfigGate) CurrentGeneration() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.generation
}

func (g *TLSECHRetryConfigGate) countRejection() {
	g.mu.Lock()
	g.stats.Rejected++
	g.mu.Unlock()
}

// InstallConfigList parses data and installs it as the configuration list for
// generation. Generations must be positive, strictly increasing and previously
// unseen; equal generations are ErrDuplicateGeneration and lower ones are
// ErrGenerationRollback. Parsed entries above the configured entry bound or
// public names above the configured byte limit are rejected without changing
// the current generation. Configuration history is retained so old generations
// stay queryable.
func (g *TLSECHRetryConfigGate) InstallConfigList(generation int, data []byte) error {
	if generation <= 0 {
		g.countRejection()
		return ErrInvalidGeneration
	}
	configs, err := ParseECHConfigList(data, g.cfg.MaxConfigEntries)
	if err != nil {
		g.countRejection()
		return err
	}
	for i := range configs {
		if len(configs[i].PublicName) > g.cfg.MaxPublicNameLen {
			g.countRejection()
			return ErrInvalidPublicName
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.lists[generation]; exists {
		g.stats.Rejected++
		return ErrDuplicateGeneration
	}
	if generation < g.generation {
		g.stats.Rejected++
		return ErrGenerationRollback
	}

	g.lists[generation] = configs
	if g.generation > 0 {
		g.stats.Rotated++
	}
	g.generation = generation
	g.stats.Installed++
	// The decision cache is generation scoped: rotation replaces the active
	// snapshot and the cached decisions must never survive it.
	g.decisions = make(map[decisionKey]ECHSelection)
	return nil
}

// ConfigList returns a copy of the configuration list installed for one
// generation.
func (g *TLSECHRetryConfigGate) ConfigList(generation int) ([]ECHConfig, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	list, ok := g.lists[generation]
	if !ok {
		return nil, false
	}
	return cloneConfigs(list), true
}

// chooseExact selects the highest offered version among entries whose public
// name is exactly outerSNI. "bound" reports whether any entry carries the
// exact outer name, distinguishing a name mismatch from a version mismatch.
func chooseExact(list []ECHConfig, outerSNI string, wanted map[uint16]struct{}) (ECHConfig, bool, bool) {
	var best *ECHConfig
	bound := false
	for i := range list {
		entry := &list[i]
		if entry.PublicName != outerSNI {
			continue
		}
		bound = true
		if _, offered := wanted[entry.Version]; !offered {
			continue
		}
		if best == nil || entry.Version > best.Version {
			best = entry
		}
	}
	if best == nil {
		return ECHConfig{}, bound, false
	}
	return *best, bound, true
}

// Select chooses the highest version configuration whose public name exactly
// equals outerSNI and whose version appears in offeredVersions. The outer name
// must use lowercase dotted labels and fit the configured byte limit; an empty
// or malformed outerSNI is ErrInvalidPublicName. A gate with no installed list
// is ErrNoConfig, a name with no installed configuration is
// ErrOuterSNIMismatch and a matching name with no offered version is
// ErrNoVersion. Selection is linearized with configuration rotation.
func (g *TLSECHRetryConfigGate) Select(outerSNI string, offeredVersions []uint16) (ECHSelection, error) {
	if err := validateOuterName(outerSNI, g.cfg.MaxPublicNameLen); err != nil {
		g.countRejection()
		return ECHSelection{}, err
	}
	offered := append([]uint16(nil), offeredVersions...)
	keyOffered := encodeVersions(offered)

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.decisions == nil {
		g.decisions = make(map[decisionKey]ECHSelection)
	}
	if g.generation == 0 || len(g.lists) == 0 {
		g.stats.Rejected++
		return ECHSelection{}, ErrNoConfig
	}

	key := decisionKey{generation: g.generation, outerSNI: outerSNI, offered: keyOffered}
	if cached, ok := g.decisions[key]; ok {
		g.stats.Selected++
		return cached, nil
	}

	chosen, bound, matched := chooseExact(g.lists[g.generation], outerSNI, versionSet(offered))
	if !bound {
		g.stats.Rejected++
		return ECHSelection{}, ErrOuterSNIMismatch
	}
	if !matched {
		g.stats.Rejected++
		return ECHSelection{}, ErrNoVersion
	}

	selection := ECHSelection{
		Version:    chosen.Version,
		ConfigID:   chosen.ConfigID,
		PublicName: chosen.PublicName,
		OuterSNI:   outerSNI,
		Generation: g.generation,
		Retry:      false,
	}
	g.decisions[key] = selection
	g.stats.Selected++
	return selection, nil
}

// highestInstalledVersion returns the highest version bound to outerSNI in one
// installed generation list.
func highestInstalledVersion(list []ECHConfig, outerSNI string) (uint16, bool) {
	highest := uint16(0)
	found := false
	for i := range list {
		if list[i].PublicName != outerSNI {
			continue
		}
		if !found || list[i].Version > highest {
			highest = list[i].Version
			found = true
		}
	}
	return highest, found
}

// AcceptRetryConfigs validates and caches a server supplied retry
// configuration list for outerSNI. The validity instant must lie strictly
// after the gate clock and no later than the configured lifetime, otherwise
// ErrRetryWindow applies. The generation must be positive, above the installed
// generation and above any cached generation for the name, otherwise
// ErrRetryGeneration applies. Every entry must bind to outerSNI exactly and the
// payload must not offer only versions below the installed versions, otherwise
// ErrOuterSNIMismatch or ErrDowngrade applies. More entries than the retry
// bound are reported as ErrRetryLimit.
func (g *TLSECHRetryConfigGate) AcceptRetryConfigs(outerSNI string, retry RetryConfigs) error {
	if err := validateOuterName(outerSNI, g.cfg.MaxPublicNameLen); err != nil {
		g.countRejection()
		return err
	}
	configs, err := ParseECHConfigList(retry.Data, g.cfg.MaxRetryEntries)
	if err != nil {
		if errors.Is(err, ErrConfigListLimit) {
			err = ErrRetryLimit
		}
		g.countRejection()
		return err
	}
	for i := range configs {
		if configs[i].PublicName != outerSNI {
			g.countRejection()
			return ErrOuterSNIMismatch
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	validFor := retry.ValidUntil.Sub(g.now)
	if validFor <= 0 || validFor > g.cfg.MaxRetryLifetime {
		g.stats.Rejected++
		return ErrRetryWindow
	}
	if retry.Generation <= 0 || retry.Generation <= g.generation {
		g.stats.Rejected++
		return ErrRetryGeneration
	}
	if existing, ok := g.retries[outerSNI]; ok && retry.Generation <= existing.Generation {
		g.stats.Rejected++
		return ErrRetryGeneration
	}
	if baseHighest, ok := highestInstalledVersion(g.lists[g.generation], outerSNI); ok {
		retryHighest := uint16(0)
		for i := range configs {
			if configs[i].Version > retryHighest {
				retryHighest = configs[i].Version
			}
		}
		if retryHighest < baseHighest {
			g.stats.Rejected++
			return ErrDowngrade
		}
	}

	g.retries[outerSNI] = RetryCacheEntry{
		OuterSNI:   outerSNI,
		Generation: retry.Generation,
		Configs:    configs,
		CachedAt:   g.now,
		ValidUntil: retry.ValidUntil,
	}
	g.stats.RetryStored++
	return nil
}

// RetryCache returns the cached retry entry for one outer server name. Expired
// entries are reported as absent but are not removed, so a later use reports
// the expiry. Entries made stale by a newer installed generation remain
// visible and are rejected when used.
func (g *TLSECHRetryConfigGate) RetryCache(outerSNI string) (RetryCacheEntry, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.retries[outerSNI]
	if !ok {
		return RetryCacheEntry{}, false
	}
	if !g.now.Before(entry.ValidUntil) {
		return RetryCacheEntry{}, false
	}
	entry.Configs = cloneConfigs(entry.Configs)
	return entry, true
}

// UseRetryConfig selects the highest version entry from the cached retry
// configuration for outerSNI. An absent cache is ErrNoRetryConfig, an expired
// one is ErrRetryExpired and one whose generation is not above the installed
// generation is ErrRetryGeneration. Expiry is evaluated before generation
// staleness so a time-invalid credential is never usable.
func (g *TLSECHRetryConfigGate) UseRetryConfig(outerSNI string) (ECHSelection, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.retries[outerSNI]
	if !ok {
		g.stats.Rejected++
		return ECHSelection{}, ErrNoRetryConfig
	}
	if !g.now.Before(entry.ValidUntil) {
		g.stats.Rejected++
		return ECHSelection{}, ErrRetryExpired
	}
	if entry.Generation <= g.generation {
		g.stats.Rejected++
		return ECHSelection{}, ErrRetryGeneration
	}

	var best *ECHConfig
	for i := range entry.Configs {
		candidate := &entry.Configs[i]
		if best == nil || candidate.Version > best.Version {
			best = candidate
		}
	}
	if best == nil {
		g.stats.Rejected++
		return ECHSelection{}, ErrNoRetryConfig
	}

	selection := ECHSelection{
		Version:    best.Version,
		ConfigID:   best.ConfigID,
		PublicName: best.PublicName,
		OuterSNI:   entry.OuterSNI,
		Generation: entry.Generation,
		Retry:      true,
		ExpiresAt:  entry.ValidUntil,
	}
	g.stats.RetryHits++
	return selection, nil
}

// RevokeRetry removes the cached retry configuration for one outer server
// name.
func (g *TLSECHRetryConfigGate) RevokeRetry(outerSNI string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.retries[outerSNI]; !ok {
		g.stats.Rejected++
		return ErrNoRetryConfig
	}
	delete(g.retries, outerSNI)
	g.stats.Revoked++
	return nil
}

// Stats reports configuration, selection, retry cache and rejection counters.
func (g *TLSECHRetryConfigGate) Stats() ECHStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

func validateSnapshotState(state *snapshotState) error {
	if state.Format != snapshotFormat || state.FormatVersion != snapshotVersion {
		return ErrBadSnapshot
	}
	if state.Generation < 0 ||
		state.Stats.Installed < 0 || state.Stats.Rotated < 0 ||
		state.Stats.Selected < 0 || state.Stats.RetryStored < 0 ||
		state.Stats.RetryHits < 0 || state.Stats.Rejected < 0 ||
		state.Stats.Revoked < 0 {
		return ErrBadSnapshot
	}
	highestGeneration := 0
	for generation, list := range state.Lists {
		if generation <= 0 {
			return ErrBadSnapshot
		}
		if generation > highestGeneration {
			highestGeneration = generation
		}
		if err := validateStoredList(list); err != nil {
			return err
		}
	}
	if len(state.Lists) == 0 {
		if state.Generation != 0 {
			return ErrBadSnapshot
		}
	} else if highestGeneration != state.Generation {
		return ErrBadSnapshot
	}
	for outerSNI, entry := range state.Retries {
		if outerSNI == "" || entry.OuterSNI != outerSNI {
			return ErrBadSnapshot
		}
		if err := validateDottedName(outerSNI); err != nil {
			return ErrBadSnapshot
		}
		if entry.Generation <= 0 || len(entry.Configs) == 0 {
			return ErrBadSnapshot
		}
		if err := validateStoredList(entry.Configs); err != nil {
			return ErrBadSnapshot
		}
		for i := range entry.Configs {
			if entry.Configs[i].PublicName != outerSNI {
				return ErrBadSnapshot
			}
		}
	}
	return nil
}

func validateStoredList(list []ECHConfig) error {
	seenConfigIDs := make(map[uint8]struct{})
	seenNamePairs := make(map[configPairKey]struct{})
	for _, entry := range list {
		if err := validateDottedName(entry.PublicName); err != nil {
			return err
		}
		if len(entry.PublicKey) == 0 || len(entry.CipherSuites) == 0 {
			return ErrMalformedConfigList
		}
		if _, duplicate := seenConfigIDs[entry.ConfigID]; duplicate {
			return ErrDuplicateConfigID
		}
		seenConfigIDs[entry.ConfigID] = struct{}{}
		pair := configPairKey{version: entry.Version, name: entry.PublicName}
		if _, duplicate := seenNamePairs[pair]; duplicate {
			return ErrDuplicatePublicName
		}
		seenNamePairs[pair] = struct{}{}
	}
	return nil
}

// Snapshot exports the clock, installed generation history, retry cache and
// counters as one batch.
func (g *TLSECHRetryConfigGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	state := snapshotState{
		Format:        snapshotFormat,
		FormatVersion: snapshotVersion,
		Now:           g.now,
		Generation:    g.generation,
		Lists:         make(map[int][]ECHConfig, len(g.lists)),
		Retries:       make(map[string]RetryCacheEntry, len(g.retries)),
		Stats:         g.stats,
	}
	for generation, list := range g.lists {
		state.Lists[generation] = cloneConfigs(list)
	}
	for outerSNI, entry := range g.retries {
		entry.Configs = cloneConfigs(entry.Configs)
		state.Retries[outerSNI] = entry
	}
	g.mu.Unlock()

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Payload:  payload,
		Checksum: hex.EncodeToString(checksum[:]),
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole gate state from a snapshot. The snapshot is
// decoded and validated before any state is swapped, so malformed input is
// reported as ErrBadSnapshot while the previous state, including all counters,
// stays untouched.
func (g *TLSECHRetryConfigGate) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if len(envelope.Payload) == 0 || len(envelope.Checksum) != snapshotChecksum {
		return ErrBadSnapshot
	}
	checksum := sha256.Sum256(envelope.Payload)
	expected := hex.EncodeToString(checksum[:])
	if subtle.ConstantTimeCompare([]byte(expected), []byte(envelope.Checksum)) != 1 {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.Payload, &state); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshotState(&state); err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	g.now = state.Now
	g.generation = state.Generation
	if state.Lists == nil {
		g.lists = make(map[int][]ECHConfig)
	} else {
		g.lists = state.Lists
	}
	if state.Retries == nil {
		g.retries = make(map[string]RetryCacheEntry)
	} else {
		g.retries = state.Retries
	}
	g.stats = state.Stats
	g.decisions = make(map[decisionKey]ECHSelection)
	g.mu.Unlock()
	return nil
}

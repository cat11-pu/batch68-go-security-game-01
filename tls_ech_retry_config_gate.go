package task

import (
	"errors"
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

// TLSECHRetryConfigGate tracks installed ECH configuration generations, the
// exact public name to outer server name binding, the per-name retry cache and
// the configuration history needed for snapshots.
type TLSECHRetryConfigGate struct {
	cfg        TLSECHConfig
	mu         sync.Mutex
	now        time.Time
	generation int
	lists      map[int][]ECHConfig
	retries    map[string]RetryCacheEntry
	stats      ECHStats
}

// NewTLSECHRetryConfigGate builds an empty gate. Zero or negative entry
// bounds, a non-positive lifetime, or a public name limit outside 1..255 are
// reported as ErrInvalidConfig.
func NewTLSECHRetryConfigGate(cfg TLSECHConfig) (*TLSECHRetryConfigGate, error) {
	return nil, errNotImplemented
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
	return nil, errNotImplemented
}

// Config returns the limits the gate was built with.
func (g *TLSECHRetryConfigGate) Config() TLSECHConfig {
	return TLSECHConfig{}
}

// SetNow moves the gate clock used for retry expiry and cache timestamps.
func (g *TLSECHRetryConfigGate) SetNow(now time.Time) {
}

// CurrentGeneration returns the highest installed configuration generation, or
// zero when no configuration list has been installed.
func (g *TLSECHRetryConfigGate) CurrentGeneration() int {
	return 0
}

// InstallConfigList parses data and installs it as the configuration list for
// generation. Generations must be positive, strictly increasing and previously
// unseen; equal generations are ErrDuplicateGeneration and lower ones are
// ErrGenerationRollback. Parsed entries above the configured entry bound or
// public names above the configured byte limit are rejected without changing
// the current generation. Configuration history is retained so old generations
// stay queryable.
func (g *TLSECHRetryConfigGate) InstallConfigList(generation int, data []byte) error {
	return errNotImplemented
}

// ConfigList returns a copy of the configuration list installed for one
// generation.
func (g *TLSECHRetryConfigGate) ConfigList(generation int) ([]ECHConfig, bool) {
	return nil, false
}

// Select chooses the highest version configuration whose public name exactly
// equals outerSNI and whose version appears in offeredVersions. The outer name
// must use lowercase dotted labels and fit the configured byte limit; an empty
// or malformed outerSNI is ErrInvalidPublicName. A gate with no installed list
// is ErrNoConfig, a name with no installed configuration is
// ErrOuterSNIMismatch and a matching name with no offered version is
// ErrNoVersion. Selection is linearized with configuration rotation.
func (g *TLSECHRetryConfigGate) Select(outerSNI string, offeredVersions []uint16) (ECHSelection, error) {
	return ECHSelection{}, errNotImplemented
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
	return errNotImplemented
}

// RetryCache returns the cached retry entry for one outer server name. Expired
// entries are reported as absent but are not removed, so a later use reports
// the expiry. Entries made stale by a newer installed generation remain
// visible and are rejected when used.
func (g *TLSECHRetryConfigGate) RetryCache(outerSNI string) (RetryCacheEntry, bool) {
	return RetryCacheEntry{}, false
}

// UseRetryConfig selects the highest version entry from the cached retry
// configuration for outerSNI. An absent cache is ErrNoRetryConfig, an expired
// one is ErrRetryExpired and one whose generation is not above the installed
// generation is ErrRetryGeneration.
func (g *TLSECHRetryConfigGate) UseRetryConfig(outerSNI string) (ECHSelection, error) {
	return ECHSelection{}, errNotImplemented
}

// RevokeRetry removes the cached retry configuration for one outer server name.
func (g *TLSECHRetryConfigGate) RevokeRetry(outerSNI string) error {
	return errNotImplemented
}

// Stats reports configuration, selection, retry cache and rejection counters.
func (g *TLSECHRetryConfigGate) Stats() ECHStats {
	return ECHStats{}
}

// Snapshot exports the clock, installed generation history, retry cache and
// counters as one batch.
func (g *TLSECHRetryConfigGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot. The snapshot is
// decoded and validated before any state is swapped, so malformed input is
// reported as ErrBadSnapshot while the previous state, including all counters,
// stays untouched.
func (g *TLSECHRetryConfigGate) Restore(data []byte) error {
	return errNotImplemented
}

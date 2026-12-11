package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the module signature gate.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrSignerExists    = errors.New("signer already registered")
	ErrSignerNotFound  = errors.New("signer not found")
	ErrSignerRevoked   = errors.New("signer revoked")
	ErrSignerInUse     = errors.New("signer still has a loaded module")
	ErrSignerModuleCap = errors.New("signer module capacity exhausted")
	ErrModuleExists    = errors.New("module already submitted")
	ErrModuleNotFound  = errors.New("module not found")
	ErrModuleLoaded    = errors.New("module already loaded")
	ErrModuleNotLoaded = errors.New("module is not loaded")
	ErrModuleBlocked   = errors.New("module blocked")
	ErrModuleStale     = errors.New("module signature generation is stale")
	ErrModuleInUse     = errors.New("module is still loaded")
	ErrModuleCap       = errors.New("module capacity exhausted")
	ErrDigestBlocked   = errors.New("module digest is blocklisted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Signer states kept by the gate.
const (
	SignerActive  = "active"
	SignerRevoked = "revoked"
)

// Module states kept by the gate.
const (
	ModuleVerified = "verified"
	ModuleLoaded   = "loaded"
	ModuleBlocked  = "blocked"
	ModuleStale    = "stale"
)

// GateConfig bounds one signature gate.
type GateConfig struct {
	MaxSigners          int
	MaxModules          int
	MaxModulesPerSigner int
	MaxComparisons      int
}

// Signer is one signing key generation.
type Signer struct {
	Name    string
	KVNO    uint64
	State   string
	Modules int
}

// Module is one submitted module image.
type Module struct {
	Name             string
	Version          string
	Digest           string
	Signer           string
	SignerGeneration uint64
	State            string
	Sequence         uint64
	Loads            int
}

// GateStats counts the activity of one gate.
type GateStats struct {
	Signers        int
	Modules        int
	Loaded         int
	Submitted      int
	Loads          int
	Unloads        int
	Blocked        int
	Stale          int
	RevokedSigners int
	Rejected       int
	Comparisons    int
}

// ModuleSignatureGate verifies module signatures against rotating signer key
// generations and admits only verified, unblocked images.
type ModuleSignatureGate struct {
	cfg       GateConfig
	mu        sync.Mutex
	seq       uint64
	signers   map[string]*signerEntry
	modules   map[string]*moduleEntry
	blocklist map[string]bool
	stats     GateStats
}

// signerEntry is one signer and its key generation.
type signerEntry struct {
	signer Signer
}

// moduleEntry is one module image and the state that is not part of its public
// view.
type moduleEntry struct {
	module Module
}

// NewModuleSignatureGate builds an empty gate with the given bounds.
func NewModuleSignatureGate(cfg GateConfig) *ModuleSignatureGate {
	return &ModuleSignatureGate{
		cfg:       cfg,
		seq:       1,
		signers:   make(map[string]*signerEntry),
		modules:   make(map[string]*moduleEntry),
		blocklist: make(map[string]bool),
	}
}

// Configure replaces the bounds of the gate.
func (g *ModuleSignatureGate) Configure(cfg GateConfig) error {
	return errNotImplemented
}

// Config returns the bounds the gate was built with.
func (g *ModuleSignatureGate) Config() GateConfig {
	return g.cfg
}

// Sequence reports the next logical sequence number.
func (g *ModuleSignatureGate) Sequence() uint64 {
	return 0
}

// AddSigner registers one signing key generation.
func (g *ModuleSignatureGate) AddSigner(name string) (Signer, error) {
	return Signer{}, errNotImplemented
}

// Signer returns one signer.
func (g *ModuleSignatureGate) Signer(name string) (Signer, bool) {
	return Signer{}, false
}

// Signers reports how many signers are registered.
func (g *ModuleSignatureGate) Signers() int {
	return 0
}

// RotateSigner advances the key generation of one signer and marks its modules
// stale.
func (g *ModuleSignatureGate) RotateSigner(name string) (Signer, int, error) {
	return Signer{}, 0, errNotImplemented
}

// RevokeSigner revokes one signer and marks its modules stale.
func (g *ModuleSignatureGate) RevokeSigner(name string) (int, error) {
	return 0, errNotImplemented
}

// SignerKey reports the current key generation of one signer.
func (g *ModuleSignatureGate) SignerKey(name string) (uint64, bool) {
	return 0, false
}

// Submit verifies and records one module image under the current signer
// generation.
func (g *ModuleSignatureGate) Submit(name, version, signer, digest string) (Module, error) {
	return Module{}, errNotImplemented
}

// Load admits one verified module.
func (g *ModuleSignatureGate) Load(name string) (Module, error) {
	return Module{}, errNotImplemented
}

// Unload returns one loaded module to the verified state.
func (g *ModuleSignatureGate) Unload(name string) (Module, error) {
	return Module{}, errNotImplemented
}

// Block blocks one verified module.
func (g *ModuleSignatureGate) Block(name string) (Module, error) {
	return Module{}, errNotImplemented
}

// Purge removes one module record that is not loaded.
func (g *ModuleSignatureGate) Purge(name string) error {
	return errNotImplemented
}

// BlockDigest adds one digest to the blocklist.
func (g *ModuleSignatureGate) BlockDigest(digest string) error {
	return errNotImplemented
}

// UnblockDigest removes one digest from the blocklist.
func (g *ModuleSignatureGate) UnblockDigest(digest string) error {
	return errNotImplemented
}

// DigestBlocked reports whether one digest is blocklisted.
func (g *ModuleSignatureGate) DigestBlocked(digest string) bool {
	return false
}

// Module returns one module record.
func (g *ModuleSignatureGate) Module(name string) (Module, bool) {
	return Module{}, false
}

// Modules reports how many module records exist.
func (g *ModuleSignatureGate) Modules() int {
	return 0
}

// LoadedModules reports how many modules are loaded.
func (g *ModuleSignatureGate) LoadedModules() int {
	return 0
}

// ModulesOf lists the module records of one signer in submission order.
func (g *ModuleSignatureGate) ModulesOf(signer string) []Module {
	return nil
}

// Stats reports the counters of the gate.
func (g *ModuleSignatureGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports signers, modules, the blocklist and counters.
func (g *ModuleSignatureGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state with a snapshot.
func (g *ModuleSignatureGate) Restore(data []byte) error {
	return errNotImplemented
}

// gateSnapshot is the serialized form written by Snapshot.
type gateSnapshot struct {
	Config    GateConfig
	Seq       uint64
	Signers   []Signer
	Modules   []Module
	Blocklist []string
	Stats     GateStats
}

// marshalGateSnapshot encodes a snapshot.
func marshalGateSnapshot(snap gateSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validGateConfig reports whether the bounds are usable.
func validGateConfig(cfg GateConfig) bool {
	return cfg.MaxSigners > 0 && cfg.MaxModules > 0 && cfg.MaxModulesPerSigner > 0 && cfg.MaxComparisons > 0
}

package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"sync/atomic"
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
	ErrSignerCap       = errors.New("signer capacity exhausted")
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

type gateCounters struct {
	signers        atomic.Int64
	modules        atomic.Int64
	loaded         atomic.Int64
	submitted      atomic.Int64
	loads          atomic.Int64
	unloads        atomic.Int64
	blocked        atomic.Int64
	stale          atomic.Int64
	revokedSigners atomic.Int64
	rejected       atomic.Int64
	comparisons    atomic.Int64
}

// ModuleSignatureGate verifies module signatures against rotating signer key
// generations and admits only verified, unblocked images.
type ModuleSignatureGate struct {
	configMu sync.RWMutex
	cfg      GateConfig

	seq atomic.Uint64

	// insertMu commits structural changes (signer registration, module
	// submission and module removal). It is deliberately tiny and is not used
	// by the admission path, which only needs read locks.
	insertMu sync.Mutex

	// mapsMu keeps the two map pointers stable for the duration of an
	// operation and gives Restore a quiescent point. Readers share it.
	mapsMu  sync.RWMutex
	signers *sync.Map // string -> *signerEntry
	modules *sync.Map // string -> *moduleEntry

	blockMu   sync.RWMutex
	blocklist map[string]struct{}

	counters gateCounters
}

// signerEntry is one signer and its key generation. rw separates read-only
// admission decisions from generation changes; orderMu protects only the
// submission-order list so independent submissions need not serialize
// admission.
type signerEntry struct {
	rw     sync.RWMutex
	signer Signer

	loaded      atomic.Int64
	moduleCount atomic.Int64

	orderMu    sync.Mutex
	head, tail *moduleEntry
}

// moduleEntry is one module image and the state that is not part of its public
// view. mu serializes load/unload/block decisions for this image.
type moduleEntry struct {
	mu      sync.Mutex
	module  Module
	signer  *signerEntry
	prev    *moduleEntry
	next    *moduleEntry
	removed bool
}

// NewModuleSignatureGate builds an empty gate with the given bounds.
func NewModuleSignatureGate(cfg GateConfig) *ModuleSignatureGate {
	gate := &ModuleSignatureGate{
		cfg:       cfg,
		signers:   &sync.Map{},
		modules:   &sync.Map{},
		blocklist: make(map[string]struct{}),
	}
	gate.seq.Store(1)
	return gate
}

// Configure replaces the bounds of the gate.
func (g *ModuleSignatureGate) Configure(cfg GateConfig) error {
	if !validGateConfig(cfg) {
		return ErrInvalidArgument
	}
	g.configMu.Lock()
	g.cfg = cfg
	g.configMu.Unlock()
	return nil
}

// Config returns the bounds the gate was built with.
func (g *ModuleSignatureGate) Config() GateConfig {
	g.configMu.RLock()
	cfg := g.cfg
	g.configMu.RUnlock()
	return cfg
}

// Sequence reports the next logical sequence number.
func (g *ModuleSignatureGate) Sequence() uint64 {
	return g.seq.Load()
}

func (g *ModuleSignatureGate) reject() {
	g.counters.rejected.Add(1)
}

func (s *signerEntry) view() Signer {
	s.rw.RLock()
	view := s.signer
	view.Modules = int(s.moduleCount.Load())
	s.rw.RUnlock()
	return view
}

func (e *moduleEntry) viewLocked() Module {
	return e.module
}

// AddSigner registers one signing key generation.
func (g *ModuleSignatureGate) AddSigner(name string) (Signer, error) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	if name == "" {
		g.reject()
		return Signer{}, ErrInvalidArgument
	}
	if _, exists := g.signers.Load(name); exists {
		g.reject()
		return Signer{}, ErrSignerExists
	}

	g.insertMu.Lock()
	defer g.insertMu.Unlock()

	if _, exists := g.signers.Load(name); exists {
		g.reject()
		return Signer{}, ErrSignerExists
	}
	if int(g.counters.signers.Load()) >= g.Config().MaxSigners {
		g.reject()
		return Signer{}, ErrSignerCap
	}

	entry := &signerEntry{signer: Signer{Name: name, KVNO: 1, State: SignerActive}}
	g.signers.Store(name, entry)
	g.counters.signers.Add(1)
	return entry.view(), nil
}

// Signer returns one signer.
func (g *ModuleSignatureGate) Signer(name string) (Signer, bool) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.signers.Load(name)
	if !ok {
		return Signer{}, false
	}
	return raw.(*signerEntry).view(), true
}

// Signers reports how many signers are registered.
func (g *ModuleSignatureGate) Signers() int {
	return int(g.counters.signers.Load())
}

// RotateSigner advances the key generation of one signer and marks its modules
// stale.
func (g *ModuleSignatureGate) RotateSigner(name string) (Signer, int, error) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.signers.Load(name)
	if !ok {
		g.reject()
		return Signer{}, 0, ErrSignerNotFound
	}
	entry := raw.(*signerEntry)

	entry.rw.Lock()
	defer entry.rw.Unlock()

	if entry.signer.State != SignerActive {
		g.reject()
		return Signer{}, 0, ErrSignerRevoked
	}
	if entry.loaded.Load() != 0 {
		g.reject()
		return Signer{}, 0, ErrSignerInUse
	}

	entry.signer.KVNO++
	stale := entry.markModulesStaleLocked()
	g.counters.stale.Add(int64(stale))
	view := entry.signer
	view.Modules = int(entry.moduleCount.Load())
	return view, stale, nil
}

// RevokeSigner revokes one signer and marks its modules stale.
func (g *ModuleSignatureGate) RevokeSigner(name string) (int, error) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.signers.Load(name)
	if !ok {
		g.reject()
		return 0, ErrSignerNotFound
	}
	entry := raw.(*signerEntry)

	entry.rw.Lock()
	defer entry.rw.Unlock()

	if entry.signer.State != SignerActive {
		g.reject()
		return 0, ErrSignerRevoked
	}
	if entry.loaded.Load() != 0 {
		g.reject()
		return 0, ErrSignerInUse
	}

	entry.signer.State = SignerRevoked
	stale := entry.markModulesStaleLocked()
	g.counters.stale.Add(int64(stale))
	g.counters.revokedSigners.Add(1)
	return stale, nil
}

// markModulesStaleLocked must be called with entry.rw held exclusively.
func (s *signerEntry) markModulesStaleLocked() int {
	stale := 0
	s.orderMu.Lock()
	for entry := s.head; entry != nil; entry = entry.next {
		entry.mu.Lock()
		if !entry.removed && entry.module.State != ModuleStale {
			entry.module.State = ModuleStale
			stale++
		}
		entry.mu.Unlock()
	}
	s.orderMu.Unlock()
	return stale
}

// SignerKey reports the current key generation of one signer.
func (g *ModuleSignatureGate) SignerKey(name string) (uint64, bool) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.signers.Load(name)
	if !ok {
		return 0, false
	}
	entry := raw.(*signerEntry)
	entry.rw.RLock()
	kvno := entry.signer.KVNO
	entry.rw.RUnlock()
	return kvno, true
}

// Submit verifies and records one module image under the current signer
// generation.
func (g *ModuleSignatureGate) Submit(name, version, signer, digest string) (Module, error) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	if name == "" || version == "" || signer == "" || digest == "" {
		g.reject()
		return Module{}, ErrInvalidArgument
	}
	if _, exists := g.modules.Load(name); exists {
		g.reject()
		return Module{}, ErrModuleExists
	}

	rawSigner, ok := g.signers.Load(signer)
	if !ok {
		g.reject()
		return Module{}, ErrSignerNotFound
	}
	signerEntry := rawSigner.(*signerEntry)

	// Hold the blocklist read lock across the whole admission decision so a
	// digest cannot be blocked between the check and the commit.
	g.blockMu.RLock()
	defer g.blockMu.RUnlock()

	signerEntry.rw.RLock()
	defer signerEntry.rw.RUnlock()

	if signerEntry.signer.State != SignerActive {
		g.reject()
		return Module{}, ErrSignerRevoked
	}

	g.counters.comparisons.Add(1)
	if _, blocked := g.blocklist[digest]; blocked {
		g.reject()
		return Module{}, ErrDigestBlocked
	}

	cfg := g.Config()
	g.insertMu.Lock()
	defer g.insertMu.Unlock()

	// Another submission may have claimed the name while we waited for the
	// insertion lock.
	if _, exists := g.modules.Load(name); exists {
		g.reject()
		return Module{}, ErrModuleExists
	}
	if int(g.counters.modules.Load()) >= cfg.MaxModules {
		g.reject()
		return Module{}, ErrModuleCap
	}
	if int(signerEntry.moduleCount.Load()) >= cfg.MaxModulesPerSigner {
		g.reject()
		return Module{}, ErrSignerModuleCap
	}

	sequence := g.seq.Add(1) - 1
	created := Module{
		Name:             name,
		Version:          version,
		Digest:           digest,
		Signer:           signer,
		SignerGeneration: signerEntry.signer.KVNO,
		State:            ModuleVerified,
		Sequence:         sequence,
		Loads:            0,
	}
	entry := &moduleEntry{module: created, signer: signerEntry}
	g.modules.Store(name, entry)

	signerEntry.orderMu.Lock()
	entry.prev = signerEntry.tail
	if signerEntry.tail != nil {
		signerEntry.tail.next = entry
	} else {
		signerEntry.head = entry
	}
	signerEntry.tail = entry
	signerEntry.orderMu.Unlock()

	g.counters.modules.Add(1)
	g.counters.submitted.Add(1)
	signerEntry.moduleCount.Add(1)

	return created, nil
}

// Load admits one verified module.
func (g *ModuleSignatureGate) Load(name string) (Module, error) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.modules.Load(name)
	if !ok {
		g.reject()
		return Module{}, ErrModuleNotFound
	}
	entry := raw.(*moduleEntry)

	// Lock order: blocklist -> signer -> module. This is the same order used
	// by Submit, so the blocklist, signer generation and module image are
	// observed as one consistent snapshot.
	g.blockMu.RLock()
	defer g.blockMu.RUnlock()

	signerEntry := entry.signer
	signerEntry.rw.RLock()
	defer signerEntry.rw.RUnlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.removed {
		g.reject()
		return Module{}, ErrModuleNotFound
	}
	if entry.module.State == ModuleLoaded {
		g.reject()
		return Module{}, ErrModuleLoaded
	}
	if entry.module.State == ModuleStale {
		g.reject()
		return Module{}, ErrModuleStale
	}
	if signerEntry.signer.State != SignerActive || signerEntry.signer.KVNO != entry.module.SignerGeneration {
		if entry.module.State != ModuleStale {
			entry.module.State = ModuleStale
			g.counters.stale.Add(1)
		}
		g.reject()
		return Module{}, ErrModuleStale
	}
	if entry.module.State == ModuleBlocked {
		g.reject()
		return Module{}, ErrModuleBlocked
	}

	g.counters.comparisons.Add(1)
	if _, blocked := g.blocklist[entry.module.Digest]; blocked {
		g.reject()
		return Module{}, ErrDigestBlocked
	}

	entry.module.State = ModuleLoaded
	entry.module.Loads++
	signerEntry.loaded.Add(1)
	g.counters.loaded.Add(1)
	g.counters.loads.Add(1)
	return entry.viewLocked(), nil
}

// Unload returns one loaded module to the verified state.
func (g *ModuleSignatureGate) Unload(name string) (Module, error) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.modules.Load(name)
	if !ok {
		return Module{}, ErrModuleNotFound
	}
	entry := raw.(*moduleEntry)
	signerEntry := entry.signer

	signerEntry.rw.RLock()
	defer signerEntry.rw.RUnlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.removed {
		return Module{}, ErrModuleNotFound
	}
	if entry.module.State != ModuleLoaded {
		return Module{}, ErrModuleNotLoaded
	}

	entry.module.State = ModuleVerified
	signerEntry.loaded.Add(-1)
	g.counters.loaded.Add(-1)
	g.counters.unloads.Add(1)
	return entry.viewLocked(), nil
}

// Block blocks one verified module.
func (g *ModuleSignatureGate) Block(name string) (Module, error) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.modules.Load(name)
	if !ok {
		g.reject()
		return Module{}, ErrModuleNotFound
	}
	entry := raw.(*moduleEntry)
	signerEntry := entry.signer

	signerEntry.rw.RLock()
	defer signerEntry.rw.RUnlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.removed {
		g.reject()
		return Module{}, ErrModuleNotFound
	}

	switch entry.module.State {
	case ModuleLoaded:
		g.reject()
		return Module{}, ErrModuleLoaded
	case ModuleBlocked:
		g.reject()
		return Module{}, ErrModuleBlocked
	case ModuleStale:
		g.reject()
		return Module{}, ErrModuleStale
	}

	if signerEntry.signer.State != SignerActive || signerEntry.signer.KVNO != entry.module.SignerGeneration {
		entry.module.State = ModuleStale
		g.counters.stale.Add(1)
		g.reject()
		return Module{}, ErrModuleStale
	}

	entry.module.State = ModuleBlocked
	g.counters.blocked.Add(1)
	return entry.viewLocked(), nil
}

// Purge removes one module record that is not loaded.
func (g *ModuleSignatureGate) Purge(name string) error {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.modules.Load(name)
	if !ok {
		g.reject()
		return ErrModuleNotFound
	}
	entry := raw.(*moduleEntry)
	signerEntry := entry.signer

	signerEntry.rw.RLock()
	defer signerEntry.rw.RUnlock()

	g.insertMu.Lock()
	defer g.insertMu.Unlock()

	signerEntry.orderMu.Lock()
	defer signerEntry.orderMu.Unlock()

	entry.mu.Lock()
	defer entry.mu.Unlock()

	if entry.removed {
		g.reject()
		return ErrModuleNotFound
	}
	if entry.module.State == ModuleLoaded {
		g.reject()
		return ErrModuleInUse
	}

	entry.removed = true
	if entry.prev != nil {
		entry.prev.next = entry.next
	} else {
		signerEntry.head = entry.next
	}
	if entry.next != nil {
		entry.next.prev = entry.prev
	} else {
		signerEntry.tail = entry.prev
	}
	entry.prev = nil
	entry.next = nil

	g.modules.Delete(name)
	g.counters.modules.Add(-1)
	signerEntry.moduleCount.Add(-1)
	return nil
}

// BlockDigest adds one digest to the blocklist.
func (g *ModuleSignatureGate) BlockDigest(digest string) error {
	if digest == "" {
		return ErrInvalidArgument
	}
	g.blockMu.Lock()
	g.blocklist[digest] = struct{}{}
	g.blockMu.Unlock()
	return nil
}

// UnblockDigest removes one digest from the blocklist.
func (g *ModuleSignatureGate) UnblockDigest(digest string) error {
	if digest == "" {
		return ErrInvalidArgument
	}
	g.blockMu.Lock()
	delete(g.blocklist, digest)
	g.blockMu.Unlock()
	return nil
}

// DigestBlocked reports whether one digest is blocklisted.
func (g *ModuleSignatureGate) DigestBlocked(digest string) bool {
	if digest == "" {
		return false
	}
	g.blockMu.RLock()
	_, blocked := g.blocklist[digest]
	g.blockMu.RUnlock()
	return blocked
}

// Module returns one module record.
func (g *ModuleSignatureGate) Module(name string) (Module, bool) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.modules.Load(name)
	if !ok {
		return Module{}, false
	}
	entry := raw.(*moduleEntry)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	if entry.removed {
		return Module{}, false
	}
	return entry.viewLocked(), true
}

// Modules reports how many module records exist.
func (g *ModuleSignatureGate) Modules() int {
	return int(g.counters.modules.Load())
}

// LoadedModules reports how many modules are loaded.
func (g *ModuleSignatureGate) LoadedModules() int {
	return int(g.counters.loaded.Load())
}

// ModulesOf lists the module records of one signer in submission order.
func (g *ModuleSignatureGate) ModulesOf(signer string) []Module {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	raw, ok := g.signers.Load(signer)
	if !ok {
		return nil
	}
	entry := raw.(*signerEntry)

	entry.rw.RLock()
	defer entry.rw.RUnlock()
	entry.orderMu.Lock()
	defer entry.orderMu.Unlock()

	modules := make([]Module, 0, int(entry.moduleCount.Load()))
	for current := entry.head; current != nil; current = current.next {
		current.mu.Lock()
		if !current.removed {
			modules = append(modules, current.module)
		}
		current.mu.Unlock()
	}
	return modules
}

// Stats reports the counters of the gate.
func (g *ModuleSignatureGate) Stats() GateStats {
	return GateStats{
		Signers:        int(g.counters.signers.Load()),
		Modules:        int(g.counters.modules.Load()),
		Loaded:         int(g.counters.loaded.Load()),
		Submitted:      int(g.counters.submitted.Load()),
		Loads:          int(g.counters.loads.Load()),
		Unloads:        int(g.counters.unloads.Load()),
		Blocked:        int(g.counters.blocked.Load()),
		Stale:          int(g.counters.stale.Load()),
		RevokedSigners: int(g.counters.revokedSigners.Load()),
		Rejected:       int(g.counters.rejected.Load()),
		Comparisons:    int(g.counters.comparisons.Load()),
	}
}

// Snapshot exports signers, modules, the blocklist and counters.
func (g *ModuleSignatureGate) Snapshot() ([]byte, error) {
	g.mapsMu.RLock()
	defer g.mapsMu.RUnlock()

	signers := make([]Signer, 0)
	g.signers.Range(func(_, value any) bool {
		entry := value.(*signerEntry)
		entry.rw.RLock()
		view := entry.signer
		view.Modules = int(entry.moduleCount.Load())
		entry.rw.RUnlock()
		signers = append(signers, view)
		return true
	})
	sort.Slice(signers, func(i, j int) bool { return signers[i].Name < signers[j].Name })

	modules := make([]Module, 0)
	g.modules.Range(func(_, value any) bool {
		entry := value.(*moduleEntry)
		entry.mu.Lock()
		if !entry.removed {
			modules = append(modules, entry.module)
		}
		entry.mu.Unlock()
		return true
	})
	sort.Slice(modules, func(i, j int) bool { return modules[i].Sequence < modules[j].Sequence })

	g.blockMu.RLock()
	blocklist := make([]string, 0, len(g.blocklist))
	for digest := range g.blocklist {
		blocklist = append(blocklist, digest)
	}
	g.blockMu.RUnlock()
	sort.Strings(blocklist)

	snap := gateSnapshot{
		Config:    g.Config(),
		Seq:       g.seq.Load(),
		Signers:   signers,
		Modules:   modules,
		Blocklist: blocklist,
		Stats:     g.Stats(),
	}
	return marshalGateSnapshot(snap)
}

// Restore replaces the whole gate state with a snapshot.
func (g *ModuleSignatureGate) Restore(data []byte) error {
	var snap gateSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validGateConfig(snap.Config) || snap.Seq == 0 {
		return ErrBadSnapshot
	}

	newSigners := make(map[string]*signerEntry, len(snap.Signers))
	for _, view := range snap.Signers {
		if view.Name == "" || view.KVNO == 0 || view.Modules < 0 {
			return ErrBadSnapshot
		}
		if view.State != SignerActive && view.State != SignerRevoked {
			return ErrBadSnapshot
		}
		if _, duplicate := newSigners[view.Name]; duplicate {
			return ErrBadSnapshot
		}
		entry := &signerEntry{signer: view}
		entry.signer.Modules = 0
		newSigners[view.Name] = entry
	}

	modules := make([]Module, 0, len(snap.Modules))
	seenNames := make(map[string]struct{}, len(snap.Modules))
	seenSequences := make(map[uint64]struct{}, len(snap.Modules))
	maxSequence := uint64(0)
	for _, module := range snap.Modules {
		if module.Name == "" || module.Version == "" || module.Digest == "" || module.Signer == "" {
			return ErrBadSnapshot
		}
		if module.State != ModuleVerified && module.State != ModuleLoaded && module.State != ModuleBlocked && module.State != ModuleStale {
			return ErrBadSnapshot
		}
		if module.Sequence == 0 || module.Loads < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := seenNames[module.Name]; duplicate {
			return ErrBadSnapshot
		}
		if _, duplicate := seenSequences[module.Sequence]; duplicate {
			return ErrBadSnapshot
		}
		signerEntry := newSigners[module.Signer]
		if signerEntry == nil {
			return ErrBadSnapshot
		}
		if module.SignerGeneration == 0 || module.SignerGeneration > signerEntry.signer.KVNO {
			return ErrBadSnapshot
		}
		staleGeneration := signerEntry.signer.State != SignerActive || module.SignerGeneration != signerEntry.signer.KVNO
		if staleGeneration && module.State != ModuleStale {
			return ErrBadSnapshot
		}
		if module.State == ModuleLoaded {
			if staleGeneration || module.Loads < 1 {
				return ErrBadSnapshot
			}
		}
		seenNames[module.Name] = struct{}{}
		seenSequences[module.Sequence] = struct{}{}
		if module.Sequence > maxSequence {
			maxSequence = module.Sequence
		}
		modules = append(modules, module)
	}
	if snap.Seq <= maxSequence {
		return ErrBadSnapshot
	}

	blocklist := make(map[string]struct{}, len(snap.Blocklist))
	for _, digest := range snap.Blocklist {
		if digest == "" {
			return ErrBadSnapshot
		}
		blocklist[digest] = struct{}{}
	}

	sort.Slice(modules, func(i, j int) bool { return modules[i].Sequence < modules[j].Sequence })

	newModules := make(map[string]*moduleEntry, len(modules))
	for _, module := range modules {
		signerEntry := newSigners[module.Signer]
		entry := &moduleEntry{module: module, signer: signerEntry}
		newModules[module.Name] = entry
		signerEntry.moduleCount.Add(1)
		if module.State == ModuleLoaded {
			signerEntry.loaded.Add(1)
		}
		if signerEntry.tail != nil {
			signerEntry.tail.next = entry
			entry.prev = signerEntry.tail
		} else {
			signerEntry.head = entry
		}
		signerEntry.tail = entry
	}

	stats := snap.Stats
	if stats.Submitted < len(modules) {
		stats.Submitted = len(modules)
	}
	if stats.Stale < 0 || stats.Blocked < 0 || stats.Loads < 0 || stats.Unloads < 0 || stats.RevokedSigners < 0 || stats.Rejected < 0 || stats.Comparisons < 0 {
		return ErrBadSnapshot
	}
	stats.Signers = len(newSigners)
	stats.Modules = len(modules)
	stats.Loaded = 0
	for _, entry := range newSigners {
		stats.Loaded += int(entry.loaded.Load())
	}

	signersMap := &sync.Map{}
	for name, entry := range newSigners {
		signersMap.Store(name, entry)
	}
	modulesMap := &sync.Map{}
	for name, entry := range newModules {
		modulesMap.Store(name, entry)
	}

	// Restore waits for in-flight readers, then takes the structural locks in
	// the same order used by writers so it cannot deadlock with admissions.
	g.mapsMu.Lock()
	defer g.mapsMu.Unlock()
	g.blockMu.Lock()
	defer g.blockMu.Unlock()
	g.insertMu.Lock()
	defer g.insertMu.Unlock()

	g.configMu.Lock()
	g.cfg = snap.Config
	g.configMu.Unlock()
	g.seq.Store(snap.Seq)
	g.signers = signersMap
	g.modules = modulesMap
	g.blocklist = blocklist

	g.counters.signers.Store(int64(stats.Signers))
	g.counters.modules.Store(int64(stats.Modules))
	g.counters.loaded.Store(int64(stats.Loaded))
	g.counters.submitted.Store(int64(stats.Submitted))
	g.counters.loads.Store(int64(stats.Loads))
	g.counters.unloads.Store(int64(stats.Unloads))
	g.counters.blocked.Store(int64(stats.Blocked))
	g.counters.stale.Store(int64(stats.Stale))
	g.counters.revokedSigners.Store(int64(stats.RevokedSigners))
	g.counters.rejected.Store(int64(stats.Rejected))
	g.counters.comparisons.Store(int64(stats.Comparisons))
	return nil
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

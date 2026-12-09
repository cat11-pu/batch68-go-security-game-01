package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// Errors reported while judging and creating hard links.
var (
	ErrInvalidRequest   = errors.New("invalid link request")
	ErrDirExists        = errors.New("directory name already registered")
	ErrDirNotFound      = errors.New("directory not found")
	ErrInodeExists      = errors.New("inode name already registered")
	ErrInodeNotFound    = errors.New("inode not found")
	ErrNameExists       = errors.New("directory entry already exists")
	ErrEntryNotFound    = errors.New("directory entry not found")
	ErrIsDirectory      = errors.New("target is a directory")
	ErrCrossDevice      = errors.New("target lives on another filesystem")
	ErrLinkLimit        = errors.New("link count limit reached")
	ErrDirBudget        = errors.New("directory entry budget exhausted")
	ErrPermissionDenied = errors.New("permission denied")
	ErrStickyDenied     = errors.New("sticky directory denies the operation")
	ErrStaleJudgement   = errors.New("target attributes changed during judgement")
	ErrBadSnapshot      = errors.New("malformed link gate snapshot")
)

// LinkConfig bounds link counts and directory entries. A non-positive bound
// means no limit.
type LinkConfig struct {
	MaxLinksPerFile  int
	MaxEntriesPerDir int
}

// CapabilityMask is one bit of the caller capability set.
type CapabilityMask uint32

const (
	CapFowner CapabilityMask = 1 << iota
)

// Credential is the effective identity and capability set of one caller.
type Credential struct {
	UID  uint32
	Caps CapabilityMask
}

// InodeID identifies one inode.
type InodeID uint64

// DirID identifies one directory.
type DirID uint64

// InodeKind distinguishes files from directories.
type InodeKind int

const (
	KindFile InodeKind = iota + 1
	KindDirectory
)

// InodeInfo is the recorded state of one inode.
type InodeInfo struct {
	ID         InodeID
	Name       string
	Kind       InodeKind
	Owner      uint32
	Mode       uint32
	Links      int
	Generation int
	FS         string
}

// LinkStats reports inode, directory and entry counters.
type LinkStats struct {
	Inodes        int
	Directories   int
	Entries       int
	Links         int
	Rejections    int
	StickyDenials int
}

// LinkTraceRecord is one metered Link adjudication. The budget fields prove
// the face-one contract: at most one snapshot and one judgement per Link,
// with the protection chain never exceeding three decision steps.
type LinkTraceRecord struct {
	Seq           uint64 `json:"seq"`
	Name          string `json:"name"`
	OK            bool   `json:"ok"`
	Code          string `json:"code,omitempty"`
	Snapshots     int    `json:"snapshots"`
	Judgements    int    `json:"judgements"`
	DecisionSteps int    `json:"decisionSteps"`
	Generation    int    `json:"generation"`
}

// GateMeter is the runtime adjudication budget meter. All fields are read
// under the gate lock through Meter.
type GateMeter struct {
	LinkCalls          int64
	LinkSuccess        int64
	LinkRejected       int64
	Snapshots          int64
	Judgements         int64
	DecisionStepsTotal int64
	MaxDecisionSteps   int
	StaleFences        int64
	RemoveCalls        int64
	RemoveRejected     int64
	RenameCalls        int64
	RenameRejected     int64
	StickyDenials      int64
	Trace              []LinkTraceRecord
}

const maxTraceRecords = 2048

const (
	snapshotMagic   = "gsb/batch68-go-safety-sys-10/protected-hardlink-gate"
	snapshotVersion = 1
)

// dirRecord is one registered directory and its flat entry table.
type dirRecord struct {
	id      DirID
	name    string
	owner   uint32
	mode    uint32
	sticky  bool
	fs      string
	entries map[string]InodeID
	order   []string
}

// inodeRecord is one registered inode.
type inodeRecord struct {
	info InodeInfo
}

// linkSnapshot is the single coherent attribute snapshot used by one Link
// adjudication. It is read once inside the gate lock.
type linkSnapshot struct {
	targetOwner uint32
	targetMode  uint32
	targetGen   int
	dirOwner    uint32
	dirMode     uint32
}

// gateState is the whole mutable state guarded by ProtectedHardlinkGate.mu.
type gateState struct {
	nextDir     DirID
	nextInode   InodeID
	dirs        map[DirID]*dirRecord
	dirByName   map[string]DirID
	inodes      map[InodeID]*inodeRecord
	inodeByName map[string]InodeID
	stats       LinkStats
	meter       GateMeter
	traceSeq    uint64
}

// ProtectedHardlinkGate owns inodes, directories and directory entries and
// decides whether one hard link may be created. Every state transition is
// serialized by mu, which also serves as the index-node lock for the Link
// judgement-to-commit critical section.
type ProtectedHardlinkGate struct {
	cfg   LinkConfig
	mu    sync.Mutex
	state *gateState
}

// NewProtectedHardlinkGate builds an empty gate with the given bounds.
func NewProtectedHardlinkGate(cfg LinkConfig) *ProtectedHardlinkGate {
	return &ProtectedHardlinkGate{cfg: cfg, state: newGateState()}
}

func newGateState() *gateState {
	return &gateState{
		nextDir:     1,
		nextInode:   1,
		dirs:        make(map[DirID]*dirRecord),
		dirByName:   make(map[string]DirID),
		inodes:      make(map[InodeID]*inodeRecord),
		inodeByName: make(map[string]InodeID),
	}
}

// Config returns the bounds the gate was built with.
func (g *ProtectedHardlinkGate) Config() LinkConfig {
	return g.cfg
}

func (g *ProtectedHardlinkGate) ensureStateLocked() *gateState {
	if g.state == nil {
		g.state = newGateState()
	}
	return g.state
}

// Meter returns a copy of the adjudication budget meter and the recent
// per-Link trace records.
func (g *ProtectedHardlinkGate) Meter() GateMeter {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()
	meter := st.meter
	meter.Trace = append([]LinkTraceRecord(nil), st.meter.Trace...)
	return meter
}

func (g *ProtectedHardlinkGate) appendTraceLocked(record LinkTraceRecord) {
	st := g.state
	st.traceSeq++
	record.Seq = st.traceSeq
	st.meter.Trace = append(st.meter.Trace, record)
	if len(st.meter.Trace) > maxTraceRecords {
		st.meter.Trace = st.meter.Trace[len(st.meter.Trace)-maxTraceRecords:]
	}
}

// privilegedCaller reports the simulation's superuser identities: effective
// UID 0 or an explicit CAP_FOWNER capability.
func privilegedCaller(caller Credential) bool {
	return caller.UID == 0 || caller.Caps&CapFowner != 0
}

// permTriple returns the rwx triple (bits r=4,w=2,x=1) applicable to caller
// for an object owned by owner. The credential carries no group set, so a
// non-owner is always classified as "other".
func permTriple(owner, mode uint32, caller Credential) uint32 {
	if caller.UID == owner {
		return (mode >> 6) & 0o7
	}
	return mode & 0o7
}

func classHasReadWrite(owner, mode uint32, caller Credential) bool {
	if privilegedCaller(caller) {
		return true
	}
	bits := permTriple(owner, mode, caller)
	return bits&0o4 != 0 && bits&0o2 != 0
}

func classHasWrite(owner, mode uint32, caller Credential) bool {
	if privilegedCaller(caller) {
		return true
	}
	bits := permTriple(owner, mode, caller)
	return bits&0o2 != 0
}

// judgeTargetProtection runs the bounded protected-hardlink chain against the
// one attribute snapshot. The chain has at most three steps:
//  1. privileged caller (root UID or CAP_FOWNER);
//  2. target owner;
//  3. non-owner holding both read and write on the target.
//
// It returns the number of decision steps evaluated (1..3) and the verdict.
func judgeTargetProtection(snap linkSnapshot, caller Credential) (int, bool) {
	if privilegedCaller(caller) {
		return 1, true
	}
	if caller.UID == snap.targetOwner {
		return 2, true
	}
	if classHasReadWrite(snap.targetOwner, snap.targetMode, caller) {
		return 3, true
	}
	return 3, false
}

// adjudicateLink performs the single permission judgement for a Link:
// directory entry creation needs directory write, then the three-step target
// protection chain. It returns the target-chain step count for metering.
func adjudicateLink(snap linkSnapshot, caller Credential) (allowed bool, steps int, err error) {
	if !classHasWrite(snap.dirOwner, snap.dirMode, caller) {
		return false, 0, ErrPermissionDenied
	}
	steps, ok := judgeTargetProtection(snap, caller)
	if !ok {
		return false, steps, ErrPermissionDenied
	}
	return true, steps, nil
}

// stickyAllows reports whether caller may remove or rename an entry inside a
// sticky directory: privileged, directory owner, or the referenced inode
// owner.
func stickyAllows(dir *dirRecord, target *inodeRecord, caller Credential) bool {
	if privilegedCaller(caller) {
		return true
	}
	if caller.UID == dir.owner {
		return true
	}
	if target != nil && caller.UID == target.info.Owner {
		return true
	}
	return false
}

func validPermMode(mode uint32) bool {
	return mode <= 0o7777
}

func removeOrderName(order []string, name string) []string {
	for i, candidate := range order {
		if candidate == name {
			return append(order[:i], order[i+1:]...)
		}
	}
	return order
}

func renameOrderName(order []string, oldName, newName string) []string {
	for i, candidate := range order {
		if candidate == oldName {
			order[i] = newName
			return order
		}
	}
	return append(order, newName)
}

// CreateDirectory registers one directory with its sticky bit and filesystem.
func (g *ProtectedHardlinkGate) CreateDirectory(name string, owner uint32, mode uint32, sticky bool, fs string) (DirID, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()

	if name == "" || fs == "" {
		return 0, ErrInvalidRequest
	}
	if !validPermMode(mode) {
		return 0, ErrInvalidRequest
	}
	if _, exists := st.dirByName[name]; exists {
		return 0, ErrDirExists
	}

	id := st.nextDir
	st.nextDir++
	st.dirs[id] = &dirRecord{
		id:      id,
		name:    name,
		owner:   owner,
		mode:    mode,
		sticky:  sticky,
		fs:      fs,
		entries: make(map[string]InodeID),
	}
	st.dirByName[name] = id
	st.stats.Directories++
	return id, nil
}

// CreateInode registers one regular file inode.
func (g *ProtectedHardlinkGate) CreateInode(name string, owner uint32, mode uint32, fs string) (InodeID, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()

	if name == "" || fs == "" {
		return 0, ErrInvalidRequest
	}
	if !validPermMode(mode) {
		return 0, ErrInvalidRequest
	}
	if _, exists := st.inodeByName[name]; exists {
		return 0, ErrInodeExists
	}

	id := st.nextInode
	st.nextInode++
	st.inodes[id] = &inodeRecord{info: InodeInfo{
		ID:         id,
		Name:       name,
		Kind:       KindFile,
		Owner:      owner,
		Mode:       mode,
		Links:      1,
		Generation: 1,
		FS:         fs,
	}}
	st.inodeByName[name] = id
	st.stats.Inodes++
	return id, nil
}

// Link judges the caller against the target and creates one directory entry.
// All checks and the commit happen in one lock-held critical section, so a
// rejected request mutates nothing and a successful request adds exactly one
// entry and exactly one link count.
func (g *ProtectedHardlinkGate) Link(dir DirID, target InodeID, name string, caller Credential) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()
	meter := &st.meter
	meter.LinkCalls++

	reject := func(code string, err error, record LinkTraceRecord) error {
		meter.LinkRejected++
		st.stats.Rejections++
		record.OK = false
		record.Code = code
		g.appendTraceLocked(record)
		return err
	}

	if name == "" {
		return reject("invalid_request", ErrInvalidRequest, LinkTraceRecord{Name: name})
	}

	dirRec := st.dirs[dir]
	if dirRec == nil {
		return reject("dir_not_found", ErrDirNotFound, LinkTraceRecord{Name: name})
	}

	inodeRec := st.inodes[target]
	if inodeRec == nil {
		return reject("inode_not_found", ErrInodeNotFound, LinkTraceRecord{Name: name})
	}
	generation := inodeRec.info.Generation

	if inodeRec.info.Kind != KindFile {
		return reject("is_directory", ErrIsDirectory, LinkTraceRecord{Name: name, Generation: generation})
	}
	if dirRec.fs != inodeRec.info.FS {
		return reject("cross_device", ErrCrossDevice, LinkTraceRecord{Name: name, Generation: generation})
	}
	if _, exists := dirRec.entries[name]; exists {
		return reject("name_exists", ErrNameExists, LinkTraceRecord{Name: name, Generation: generation})
	}
	if g.cfg.MaxLinksPerFile > 0 && inodeRec.info.Links >= g.cfg.MaxLinksPerFile {
		return reject("link_limit", ErrLinkLimit, LinkTraceRecord{Name: name, Generation: generation})
	}
	if g.cfg.MaxEntriesPerDir > 0 && len(dirRec.entries) >= g.cfg.MaxEntriesPerDir {
		return reject("dir_budget", ErrDirBudget, LinkTraceRecord{Name: name, Generation: generation})
	}

	// Face-one core: exactly one attribute snapshot and one permission
	// judgement for this Link, both inside the lock.
	snapshot := linkSnapshot{
		targetOwner: inodeRec.info.Owner,
		targetMode:  inodeRec.info.Mode,
		targetGen:   inodeRec.info.Generation,
		dirOwner:    dirRec.owner,
		dirMode:     dirRec.mode,
	}
	meter.Snapshots++
	meter.Judgements++

	allowed, steps, decisionErr := adjudicateLink(snapshot, caller)
	meter.DecisionStepsTotal += int64(steps)
	if steps > meter.MaxDecisionSteps {
		meter.MaxDecisionSteps = steps
	}
	if !allowed {
		return reject("permission_denied", decisionErr, LinkTraceRecord{
			Name: name, Snapshots: 1, Judgements: 1, DecisionSteps: steps, Generation: generation,
		})
	}

	// Generation fence: the attributes adjudicated must be the attributes
	// being committed. Any owner/mode rotation invalidates the whole op.
	if inodeRec.info.Generation != snapshot.targetGen {
		meter.StaleFences++
		return reject("stale_judgement", ErrStaleJudgement, LinkTraceRecord{
			Name: name, Snapshots: 1, Judgements: 1, DecisionSteps: steps, Generation: generation,
		})
	}

	// Atomic commit: map insertion and counter advance cannot fail and no
	// earlier step mutated any state, so there is no half-created entry and
	// no pre-incremented link count.
	dirRec.entries[name] = target
	dirRec.order = append(dirRec.order, name)
	inodeRec.info.Links++
	st.stats.Entries++
	st.stats.Links++
	meter.LinkSuccess++

	g.appendTraceLocked(LinkTraceRecord{
		Name:          name,
		OK:            true,
		Snapshots:     1,
		Judgements:    1,
		DecisionSteps: steps,
		Generation:    inodeRec.info.Generation,
	})
	return nil
}

// Remove deletes one directory entry after directory-write and sticky
// directory judgement.
func (g *ProtectedHardlinkGate) Remove(dir DirID, name string, caller Credential) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()
	meter := &st.meter
	meter.RemoveCalls++

	reject := func(err error) error {
		meter.RemoveRejected++
		st.stats.Rejections++
		return err
	}

	if name == "" {
		return reject(ErrInvalidRequest)
	}
	dirRec := st.dirs[dir]
	if dirRec == nil {
		return reject(ErrDirNotFound)
	}
	target, exists := dirRec.entries[name]
	if !exists {
		return reject(ErrEntryNotFound)
	}
	inodeRec := st.inodes[target]

	if !classHasWrite(dirRec.owner, dirRec.mode, caller) {
		return reject(ErrPermissionDenied)
	}
	if dirRec.sticky && !stickyAllows(dirRec, inodeRec, caller) {
		st.stats.StickyDenials++
		meter.StickyDenials++
		return reject(ErrStickyDenied)
	}

	delete(dirRec.entries, name)
	dirRec.order = removeOrderName(dirRec.order, name)
	if inodeRec != nil && inodeRec.info.Links > 0 {
		inodeRec.info.Links--
	}
	st.stats.Entries--
	return nil
}

// Rename moves one directory entry after directory-write and sticky
// directory judgement. Link counts are unchanged.
func (g *ProtectedHardlinkGate) Rename(dir DirID, oldName, newName string, caller Credential) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()
	meter := &st.meter
	meter.RenameCalls++

	reject := func(err error) error {
		meter.RenameRejected++
		st.stats.Rejections++
		return err
	}

	if oldName == "" || newName == "" {
		return reject(ErrInvalidRequest)
	}
	dirRec := st.dirs[dir]
	if dirRec == nil {
		return reject(ErrDirNotFound)
	}
	target, exists := dirRec.entries[oldName]
	if !exists {
		return reject(ErrEntryNotFound)
	}
	if newName != oldName {
		if _, collision := dirRec.entries[newName]; collision {
			return reject(ErrNameExists)
		}
	}

	if !classHasWrite(dirRec.owner, dirRec.mode, caller) {
		return reject(ErrPermissionDenied)
	}
	inodeRec := st.inodes[target]
	if dirRec.sticky && !stickyAllows(dirRec, inodeRec, caller) {
		st.stats.StickyDenials++
		meter.StickyDenials++
		return reject(ErrStickyDenied)
	}

	if newName == oldName {
		return nil
	}
	delete(dirRec.entries, oldName)
	dirRec.entries[newName] = target
	dirRec.order = renameOrderName(dirRec.order, oldName, newName)
	return nil
}

// Lookup returns the inode referenced by one directory entry.
func (g *ProtectedHardlinkGate) Lookup(dir DirID, name string) (InodeInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()

	dirRec := st.dirs[dir]
	if dirRec == nil {
		return InodeInfo{}, ErrDirNotFound
	}
	target, exists := dirRec.entries[name]
	if !exists {
		return InodeInfo{}, ErrEntryNotFound
	}
	inodeRec := st.inodes[target]
	if inodeRec == nil {
		return InodeInfo{}, ErrEntryNotFound
	}
	return inodeRec.info, nil
}

// Stat returns the recorded state of one inode.
func (g *ProtectedHardlinkGate) Stat(inode InodeID) (InodeInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()

	inodeRec := st.inodes[inode]
	if inodeRec == nil {
		return InodeInfo{}, ErrInodeNotFound
	}
	return inodeRec.info, nil
}

// SetMode replaces the permission bits of one inode and advances its
// generation. A rejected change leaves mode and generation untouched.
func (g *ProtectedHardlinkGate) SetMode(inode InodeID, mode uint32) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()

	inodeRec := st.inodes[inode]
	if inodeRec == nil {
		return ErrInodeNotFound
	}
	if !validPermMode(mode) {
		return ErrInvalidRequest
	}
	inodeRec.info.Mode = mode
	inodeRec.info.Generation++
	return nil
}

// SetOwner replaces the owner of one inode and advances its generation.
func (g *ProtectedHardlinkGate) SetOwner(inode InodeID, owner uint32) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()

	inodeRec := st.inodes[inode]
	if inodeRec == nil {
		return ErrInodeNotFound
	}
	inodeRec.info.Owner = owner
	inodeRec.info.Generation++
	return nil
}

// Stats reports inode, directory, entry and rejection counters.
func (g *ProtectedHardlinkGate) Stats() LinkStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.ensureStateLocked().stats
}

// CheckInvariants audits the complete mutable state under the index-node lock
// and returns an error describing the first violated invariant. It is the
// authoritative verification hook used by the dynamic stress harness and
// white-box tests; every Link/Remove/Rename commit maintains the same
// relations inside its locked critical section.
//
// Verified relations:
//   - the name->ID indexes agree with the record maps;
//   - each directory entry table and its ordered name list agree exactly;
//   - every entry references an existing inode;
//   - each inode link count equals its baseline one plus the number of
//     directory entries referencing it across all directories;
//   - the Stats gauges Inodes/Directories/Entries match the records.
func (g *ProtectedHardlinkGate) CheckInvariants() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()

	if len(st.dirByName) != len(st.dirs) {
		return fmt.Errorf("dir name index size %d != dir records %d", len(st.dirByName), len(st.dirs))
	}
	for name, id := range st.dirByName {
		dirRec := st.dirs[id]
		if dirRec == nil {
			return fmt.Errorf("dirByName[%q] -> id %d has no record", name, id)
		}
		if dirRec.name != name {
			return fmt.Errorf("dir record %d carries name %q but is indexed as %q", id, dirRec.name, name)
		}
	}
	if len(st.inodeByName) != len(st.inodes) {
		return fmt.Errorf("inode name index size %d != inode records %d", len(st.inodeByName), len(st.inodes))
	}
	for name, id := range st.inodeByName {
		inodeRec := st.inodes[id]
		if inodeRec == nil {
			return fmt.Errorf("inodeByName[%q] -> id %d has no record", name, id)
		}
		if inodeRec.info.Name != name {
			return fmt.Errorf("inode record %d carries name %q but is indexed as %q", id, inodeRec.info.Name, name)
		}
	}

	refCounts := make(map[InodeID]int, len(st.inodes))
	entryTotal := 0
	for dirID, dirRec := range st.dirs {
		if len(dirRec.order) != len(dirRec.entries) {
			return fmt.Errorf("dir %d (%q): order length %d != entry table %d",
				dirID, dirRec.name, len(dirRec.order), len(dirRec.entries))
		}
		seen := make(map[string]bool, len(dirRec.order))
		for _, name := range dirRec.order {
			if name == "" {
				return fmt.Errorf("dir %d (%q): empty name in order list", dirID, dirRec.name)
			}
			if seen[name] {
				return fmt.Errorf("dir %d (%q): duplicate ordered entry %q", dirID, dirRec.name, name)
			}
			seen[name] = true
			inodeID, ok := dirRec.entries[name]
			if !ok {
				return fmt.Errorf("dir %d (%q): ordered name %q missing from entry table", dirID, dirRec.name, name)
			}
			if _, ok := st.inodes[inodeID]; !ok {
				return fmt.Errorf("dir %d (%q): entry %q references unknown inode %d",
					dirID, dirRec.name, name, inodeID)
			}
			refCounts[inodeID]++
			entryTotal++
		}
		for name := range dirRec.entries {
			if !seen[name] {
				return fmt.Errorf("dir %d (%q): entry %q exists in table but not in order", dirID, dirRec.name, name)
			}
		}
	}

	for inodeID, inodeRec := range st.inodes {
		wantLinks := 1 + refCounts[inodeID]
		if inodeRec.info.Links != wantLinks {
			return fmt.Errorf("inode %d (%q): Links=%d want %d (referencing entries=%d)",
				inodeID, inodeRec.info.Name, inodeRec.info.Links, wantLinks, refCounts[inodeID])
		}
		if inodeRec.info.Generation < 1 {
			return fmt.Errorf("inode %d (%q): generation %d is below one",
				inodeID, inodeRec.info.Name, inodeRec.info.Generation)
		}
	}

	if st.stats.Inodes != len(st.inodes) {
		return fmt.Errorf("stats.Inodes=%d want %d", st.stats.Inodes, len(st.inodes))
	}
	if st.stats.Directories != len(st.dirs) {
		return fmt.Errorf("stats.Directories=%d want %d", st.stats.Directories, len(st.dirs))
	}
	if st.stats.Entries != entryTotal {
		return fmt.Errorf("stats.Entries=%d want %d", st.stats.Entries, entryTotal)
	}
	return nil
}

type snapshotFile struct {
	Magic       string          `json:"magic"`
	Version     int             `json:"version"`
	NextDirID   DirID           `json:"nextDirId"`
	NextInodeID InodeID         `json:"nextInodeId"`
	Stats       LinkStats       `json:"stats"`
	Dirs        []snapshotDir   `json:"dirs"`
	Inodes      []snapshotInode `json:"inodes"`
}

type snapshotDir struct {
	ID      DirID              `json:"id"`
	Name    string             `json:"name"`
	Owner   uint32             `json:"owner"`
	Mode    uint32             `json:"mode"`
	Sticky  bool               `json:"sticky"`
	FS      string             `json:"fs"`
	Entries map[string]InodeID `json:"entries"`
	Order   []string           `json:"order"`
}

type snapshotInode struct {
	Info InodeInfo `json:"info"`
}

// Snapshot exports inodes, directories, entries and counters as one
// versioned, self-describing JSON document.
func (g *ProtectedHardlinkGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st := g.ensureStateLocked()

	doc := snapshotFile{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		NextDirID:   st.nextDir,
		NextInodeID: st.nextInode,
		Stats:       st.stats,
	}

	dirIDs := make([]DirID, 0, len(st.dirs))
	for id := range st.dirs {
		dirIDs = append(dirIDs, id)
	}
	sort.Slice(dirIDs, func(i, j int) bool { return dirIDs[i] < dirIDs[j] })
	for _, id := range dirIDs {
		dirRec := st.dirs[id]
		entries := make(map[string]InodeID, len(dirRec.entries))
		for name, inodeID := range dirRec.entries {
			entries[name] = inodeID
		}
		doc.Dirs = append(doc.Dirs, snapshotDir{
			ID:      dirRec.id,
			Name:    dirRec.name,
			Owner:   dirRec.owner,
			Mode:    dirRec.mode,
			Sticky:  dirRec.sticky,
			FS:      dirRec.fs,
			Entries: entries,
			Order:   append([]string(nil), dirRec.order...),
		})
	}

	inodeIDs := make([]InodeID, 0, len(st.inodes))
	for id := range st.inodes {
		inodeIDs = append(inodeIDs, id)
	}
	sort.Slice(inodeIDs, func(i, j int) bool { return inodeIDs[i] < inodeIDs[j] })
	for _, id := range inodeIDs {
		doc.Inodes = append(doc.Inodes, snapshotInode{Info: st.inodes[id].info})
	}

	return json.Marshal(doc)
}

func decodeSnapshot(data []byte) (*snapshotFile, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var doc snapshotFile
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("%w: trailing data after snapshot", ErrBadSnapshot)
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return nil, fmt.Errorf("%w: unknown magic or version", ErrBadSnapshot)
	}
	return &doc, nil
}

func badSnapshot(reason string) error {
	return fmt.Errorf("%w: %s", ErrBadSnapshot, reason)
}

// Restore replaces the whole gate state from a snapshot. The document is
// fully decoded and validated into a fresh state before the live state is
// swapped, so a malformed snapshot leaves the current gate untouched.
func (g *ProtectedHardlinkGate) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	restored := newGateState()
	restored.nextDir = doc.NextDirID
	restored.nextInode = doc.NextInodeID

	for _, item := range doc.Inodes {
		info := item.Info
		if info.ID == 0 {
			return badSnapshot("inode id is zero")
		}
		if _, dup := restored.inodes[info.ID]; dup {
			return badSnapshot("duplicate inode id")
		}
		if info.Name == "" || info.FS == "" {
			return badSnapshot("inode missing name or filesystem")
		}
		if info.Kind != KindFile && info.Kind != KindDirectory {
			return badSnapshot("unknown inode kind")
		}
		if !validPermMode(info.Mode) {
			return badSnapshot("invalid inode mode")
		}
		if info.Links < 1 || info.Generation < 1 {
			return badSnapshot("inode counters out of range")
		}
		if _, dup := restored.inodeByName[info.Name]; dup {
			return badSnapshot("duplicate inode name")
		}
		restored.inodes[info.ID] = &inodeRecord{info: info}
		restored.inodeByName[info.Name] = info.ID
		if info.ID >= restored.nextInode {
			restored.nextInode = info.ID + 1
		}
	}

	var entryCount int
	for _, item := range doc.Dirs {
		if item.ID == 0 {
			return badSnapshot("directory id is zero")
		}
		if _, dup := restored.dirs[item.ID]; dup {
			return badSnapshot("duplicate directory id")
		}
		if item.Name == "" || item.FS == "" {
			return badSnapshot("directory missing name or filesystem")
		}
		if !validPermMode(item.Mode) {
			return badSnapshot("invalid directory mode")
		}
		if _, dup := restored.dirByName[item.Name]; dup {
			return badSnapshot("duplicate directory name")
		}
		if len(item.Order) != len(item.Entries) {
			return badSnapshot("directory order and entries disagree")
		}

		dirRec := &dirRecord{
			id:      item.ID,
			name:    item.Name,
			owner:   item.Owner,
			mode:    item.Mode,
			sticky:  item.Sticky,
			fs:      item.FS,
			entries: make(map[string]InodeID, len(item.Entries)),
			order:   append([]string(nil), item.Order...),
		}
		seen := make(map[string]bool, len(item.Order))
		for _, name := range item.Order {
			inodeID, ok := item.Entries[name]
			if !ok {
				return badSnapshot("ordered entry missing from table")
			}
			if seen[name] {
				return badSnapshot("duplicate ordered entry")
			}
			seen[name] = true
			if _, ok := restored.inodes[inodeID]; !ok {
				return badSnapshot("entry references unknown inode")
			}
			dirRec.entries[name] = inodeID
			entryCount++
		}
		for name := range item.Entries {
			if !seen[name] {
				return badSnapshot("entry missing from order")
			}
		}

		restored.dirs[item.ID] = dirRec
		restored.dirByName[item.Name] = item.ID
		if item.ID >= restored.nextDir {
			restored.nextDir = item.ID + 1
		}
	}

	if doc.Stats.Inodes != len(restored.inodes) ||
		doc.Stats.Directories != len(restored.dirs) ||
		doc.Stats.Entries != entryCount {
		return badSnapshot("stats gauges inconsistent with records")
	}
	// The per-inode link count is derived from the restored entry graph:
	// CreateInode establishes the baseline one link, and each directory
	// entry referencing the inode contributes exactly one more.
	refCounts := make(map[InodeID]int, len(restored.inodes))
	for _, item := range doc.Dirs {
		for _, inodeID := range item.Entries {
			refCounts[inodeID]++
		}
	}
	for _, item := range doc.Inodes {
		wantLinks := 1 + refCounts[item.Info.ID]
		if item.Info.Links != wantLinks {
			return badSnapshot(fmt.Sprintf("inode %d link count %d inconsistent with %d referencing entries (want %d)",
				item.Info.ID, item.Info.Links, refCounts[item.Info.ID], wantLinks))
		}
	}
	if doc.Stats.Links < 0 || doc.Stats.Rejections < 0 || doc.Stats.StickyDenials < 0 {
		return badSnapshot("stats counters out of range")
	}
	restored.stats = doc.Stats

	g.state = restored
	return nil
}

package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
)

// Errors reported by the subtree mover.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrDirExists        = errors.New("directory already exists")
	ErrDirNotFound      = errors.New("directory not found")
	ErrEntryExists      = errors.New("entry already exists")
	ErrEntryNotFound    = errors.New("entry not found")
	ErrMoveTargetInside = errors.New("move target is inside the source subtree")
	ErrMoveTargetBusy   = errors.New("move target already exists")
	ErrMoveLeaseExists  = errors.New("source already has an active move lease")
	ErrLeaseNotFound    = errors.New("move lease not found")
	ErrLeasePhase       = errors.New("move lease is in the wrong phase")
	ErrDirCap           = errors.New("directory capacity exhausted")
	ErrEntryCap         = errors.New("entry capacity exhausted")
	ErrShardCap         = errors.New("shard capacity exhausted")
	ErrDepthCap         = errors.New("directory depth limit exceeded")
	ErrTombstoneCap     = errors.New("tombstone window capacity exhausted")
	ErrHandleFenced     = errors.New("directory handle generation is fenced")
	ErrHandleClosed     = errors.New("directory handle already closed")
	ErrBadCatalog       = errors.New("malformed catalog")
)

// Directory states kept by the mover.
const (
	DirLive    = "live"
	DirMoving  = "moving"
	DirRemoved = "removed"
)

// Entry states kept by the mover.
const (
	EntryStable    = "stable"
	EntryMigrating = "migrating"
)

// Move lease states kept by the mover.
const (
	LeaseStaged     = "staged"
	LeaseTombstoned = "tombstoned"
	LeaseFlipped    = "flipped"
	LeaseDrained    = "drained"
	LeaseAbandoned  = "abandoned"
)

// Tombstone states kept by the mover.
const (
	TombstoneWritten = "written"
	TombstoneDrained = "drained"
)

// Directory handle states kept by the mover.
const (
	HandleLive   = "live"
	HandleFenced = "fenced"
	HandleClosed = "closed"
)

const (
	catalogFormat  = "subtree-mover/v1"
	maxCommitShard = 48
)

// MoveConfig bounds one catalog.
type MoveConfig struct {
	MaxDirs       int
	MaxEntries    int
	MaxShards     int
	MaxDepth      int
	MaxTombstones int
}

// Directory is the externally visible state of one directory.
type Directory struct {
	DirID      string
	Path       string
	ParentID   string
	Depth      int
	ShardID    int
	State      string
	Generation uint64
}

// DirEntry is one child name under a directory.
type DirEntry struct {
	ParentID   string
	Name       string
	DirID      string
	Kind       string
	Size       int64
	State      string
	ShardID    int
	Generation uint64
}

// MoveLease is one staged subtree reparenting.
type MoveLease struct {
	LeaseID     string
	SrcPath     string
	DstPath     string
	SrcDirID    string
	DstParentID string
	State       string
	SourceShard int
	TargetShard int
	Generation  uint64
}

// Tombstone marks one old path prefix that must stop resolving.
type Tombstone struct {
	LeaseID    string
	PathPrefix string
	State      string
	Generation uint64
}

// DirHandle is one open handle to a directory generation.
type DirHandle struct {
	HandleID   string
	DirID      string
	Path       string
	State      string
	Generation uint64
	FenceEpoch uint64
}

// MoveStats counts the activity of one catalog.
type MoveStats struct {
	Dirs       int
	Files      int
	Entries    int
	Shards     int
	Leases     int
	Staged     int
	Tombstoned int
	Flipped    int
	Drained    int
	Abandoned  int
	Handles    int
	Fenced     int
	Rejected   int
	Tombstones int
}

type leaseMeta struct {
	OldParentID string
	OldName     string
}

// SubtreeMover stages subtree reparenting as a move lease, writes tombstones
// for the old paths, flips the catalog shard pointers and fences handles
// that still reference the pre-move generation.
type SubtreeMover struct {
	cfg          MoveConfig
	shardCount   int
	mu           sync.Mutex
	seq          uint64
	dirs         map[string]*Directory
	byPath       map[string]string
	entries      map[string]map[string]*DirEntry
	leases       map[string]*MoveLease
	leaseMeta    map[string]leaseMeta
	tombstones   map[string][]Tombstone
	tombstoneSet map[string]string
	handles      map[string]*DirHandle
	fences       map[string]uint64
	publicStaged map[string]struct{}
	activeLeases map[string]string
	reservations map[string]string
	shardUse     map[int]int
	entryCount   int
	fileCount    int
	stats        MoveStats
}

// NewSubtreeMover builds a catalog with a single root directory.
func NewSubtreeMover(cfg MoveConfig) *SubtreeMover {
	root := &Directory{
		DirID:      "dir-root",
		Path:       "/",
		ParentID:   "",
		Depth:      0,
		ShardID:    0,
		State:      DirLive,
		Generation: 1,
	}
	return &SubtreeMover{
		cfg:          cfg,
		shardCount:   shardCountFor(cfg),
		seq:          1,
		dirs:         map[string]*Directory{root.DirID: root},
		byPath:       map[string]string{root.Path: root.DirID},
		entries:      make(map[string]map[string]*DirEntry),
		leases:       make(map[string]*MoveLease),
		leaseMeta:    make(map[string]leaseMeta),
		tombstones:   make(map[string][]Tombstone),
		tombstoneSet: make(map[string]string),
		handles:      make(map[string]*DirHandle),
		fences:       make(map[string]uint64),
		publicStaged: make(map[string]struct{}),
		activeLeases: make(map[string]string),
		reservations: make(map[string]string),
		shardUse:     map[int]int{0: 1},
	}
}

// ApplyLimits replaces the bounds of the catalog.
func (m *SubtreeMover) ApplyLimits(cfg MoveConfig) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validMoveConfig(cfg) {
		return ErrInvalidArgument
	}
	if cfg.MaxDirs < len(m.dirs) || cfg.MaxEntries < m.entryCount ||
		cfg.MaxTombstones < m.tombstoneCountLocked() {
		return ErrInvalidArgument
	}
	maxDepth := 0
	for _, dir := range m.dirs {
		if dir.Depth > maxDepth {
			maxDepth = dir.Depth
		}
	}
	if cfg.MaxDepth < maxDepth {
		return ErrInvalidArgument
	}
	nextShardCount := shardCountFor(cfg)
	for shard := range m.shardUse {
		if shard >= nextShardCount {
			return ErrInvalidArgument
		}
	}
	m.cfg = cfg
	m.shardCount = nextShardCount
	m.bumpSequenceLocked()
	return nil
}

// Limits returns the bounds the catalog was built with.
func (m *SubtreeMover) Limits() MoveConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg
}

// Sequence reports the next logical sequence number.
func (m *SubtreeMover) Sequence() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seq
}

// CreateDirectory creates one directory under an existing parent path.
func (m *SubtreeMover) CreateDirectory(parentPath, name string) (Directory, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validMoveConfig(m.cfg) || !validName(name) {
		return Directory{}, ErrInvalidArgument
	}
	parentPath, ok := canonicalPath(parentPath)
	if !ok {
		return Directory{}, ErrInvalidArgument
	}
	parent, ok := m.resolveVisibleLocked(parentPath)
	if !ok {
		return Directory{}, ErrDirNotFound
	}
	if _, fenced := m.tombstoneSet[parent.Path]; fenced {
		return Directory{}, ErrDirNotFound
	}
	if existing := m.entries[parent.DirID][name]; existing != nil {
		if existing.Kind == "dir" {
			return Directory{}, ErrDirExists
		}
		return Directory{}, ErrEntryExists
	}
	newPath := childPath(parent.Path, name)
	if leaseID, reserved := m.reservations[newPath]; reserved && leaseID != "" {
		return Directory{}, ErrEntryExists
	}
	if _, fenced := m.tombstoneSet[newPath]; fenced {
		return Directory{}, ErrEntryExists
	}
	if len(m.dirs)+1 > m.cfg.MaxDirs {
		return Directory{}, ErrDirCap
	}
	if m.entryCount+1 > m.cfg.MaxEntries {
		return Directory{}, ErrEntryCap
	}
	depth := parent.Depth + 1
	if depth > m.cfg.MaxDepth {
		return Directory{}, ErrDepthCap
	}
	sequence := m.bumpSequenceLocked()
	dir := &Directory{
		DirID:      fmt.Sprintf("dir-%d", sequence),
		Path:       childPath(parent.Path, name),
		ParentID:   parent.DirID,
		Depth:      depth,
		ShardID:    m.shardForParentLocked(parent.DirID),
		State:      DirLive,
		Generation: 1,
	}
	entry := &DirEntry{
		ParentID:   parent.DirID,
		Name:       name,
		DirID:      dir.DirID,
		Kind:       "dir",
		State:      EntryStable,
		ShardID:    dir.ShardID,
		Generation: 1,
	}
	m.dirs[dir.DirID] = dir
	m.byPath[dir.Path] = dir.DirID
	if m.entries[parent.DirID] == nil {
		m.entries[parent.DirID] = make(map[string]*DirEntry)
	}
	m.entries[parent.DirID][name] = entry
	m.entryCount++
	m.shardUse[dir.ShardID]++
	return *dir, nil
}

// CreateFile binds one file entry under an existing directory.
func (m *SubtreeMover) CreateFile(parentPath, name string, size int64) (DirEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validMoveConfig(m.cfg) || !validName(name) || size < 0 {
		return DirEntry{}, ErrInvalidArgument
	}
	parentPath, ok := canonicalPath(parentPath)
	if !ok {
		return DirEntry{}, ErrInvalidArgument
	}
	parent, ok := m.resolveVisibleLocked(parentPath)
	if !ok {
		return DirEntry{}, ErrDirNotFound
	}
	if _, fenced := m.tombstoneSet[parent.Path]; fenced {
		return DirEntry{}, ErrDirNotFound
	}
	if existing := m.entries[parent.DirID][name]; existing != nil {
		return DirEntry{}, ErrEntryExists
	}
	newPath := childPath(parent.Path, name)
	if leaseID, reserved := m.reservations[newPath]; reserved && leaseID != "" {
		return DirEntry{}, ErrEntryExists
	}
	if _, fenced := m.tombstoneSet[newPath]; fenced {
		return DirEntry{}, ErrEntryExists
	}
	if m.entryCount+1 > m.cfg.MaxEntries {
		return DirEntry{}, ErrEntryCap
	}
	sequence := m.bumpSequenceLocked()
	entry := &DirEntry{
		ParentID:   parent.DirID,
		Name:       name,
		DirID:      fmt.Sprintf("file-%d", sequence),
		Kind:       "file",
		Size:       size,
		State:      EntryStable,
		ShardID:    m.shardForParentLocked(parent.DirID),
		Generation: 1,
	}
	if m.entries[parent.DirID] == nil {
		m.entries[parent.DirID] = make(map[string]*DirEntry)
	}
	m.entries[parent.DirID][name] = entry
	m.entryCount++
	m.fileCount++
	m.shardUse[entry.ShardID]++
	return *entry, nil
}

// StageMove offers a move lease for one source subtree and records the target
// parent without changing parent links yet.
func (m *SubtreeMover) StageMove(srcPath, dstParentPath string) (MoveLease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, err := m.stageMoveLocked(srcPath, dstParentPath)
	if err != nil {
		m.stats.Rejected++
	}
	return lease, err
}

func (m *SubtreeMover) stageMoveLocked(srcPath, dstParentPath string) (MoveLease, error) {
	if !validMoveConfig(m.cfg) {
		return MoveLease{}, ErrInvalidArgument
	}
	srcPath, ok := canonicalPath(srcPath)
	if !ok || srcPath == "/" {
		return MoveLease{}, ErrInvalidArgument
	}
	dstParentPath, ok = canonicalPath(dstParentPath)
	if !ok {
		return MoveLease{}, ErrInvalidArgument
	}
	src, ok := m.resolveVisibleLocked(srcPath)
	if !ok {
		return MoveLease{}, ErrDirNotFound
	}
	dstParent, ok := m.resolveVisibleLocked(dstParentPath)
	if !ok {
		return MoveLease{}, ErrDirNotFound
	}
	if dstParent.State != DirLive {
		return MoveLease{}, ErrMoveTargetBusy
	}
	for sourceID, leaseID := range m.activeLeases {
		other := m.leases[leaseID]
		if other != nil && activeLeaseState(other.State) && m.isAncestorLocked(sourceID, dstParent.DirID) {
			return MoveLease{}, ErrMoveTargetBusy
		}
	}
	if m.isAncestorLocked(src.DirID, dstParent.DirID) {
		return MoveLease{}, ErrMoveTargetInside
	}
	for sourceID, leaseID := range m.activeLeases {
		other := m.leases[leaseID]
		if other == nil || !activeLeaseState(other.State) {
			continue
		}
		if sourceID == src.DirID || m.isAncestorLocked(sourceID, src.DirID) ||
			m.isAncestorLocked(src.DirID, sourceID) {
			return MoveLease{}, ErrMoveLeaseExists
		}
		if m.isAncestorLocked(src.DirID, other.DstParentID) {
			return MoveLease{}, ErrMoveLeaseExists
		}
	}
	name := pathBase(srcPath)
	dstPath := childPath(dstParent.Path, name)
	if m.targetBusyLocked(dstParent.DirID, name, dstPath, "") {
		return MoveLease{}, ErrMoveTargetBusy
	}
	dirs, _, err := m.collectSubtreeLocked(src.DirID)
	if err != nil {
		return MoveLease{}, err
	}
	deltaDepth := dstParent.Depth + 1 - src.Depth
	maxDepth := 0
	for _, dir := range dirs {
		if dir.Depth > maxDepth {
			maxDepth = dir.Depth
		}
	}
	if maxDepth+deltaDepth > m.cfg.MaxDepth {
		return MoveLease{}, ErrDepthCap
	}
	sequence := m.bumpSequenceLocked()
	lease := &MoveLease{
		LeaseID:     fmt.Sprintf("lease-%d", sequence),
		SrcPath:     src.Path,
		DstPath:     dstPath,
		SrcDirID:    src.DirID,
		DstParentID: dstParent.DirID,
		State:       LeaseStaged,
		SourceShard: src.ShardID,
		TargetShard: m.shardForParentLocked(dstParent.DirID),
		Generation:  src.Generation,
	}
	m.leases[lease.LeaseID] = lease
	m.leaseMeta[lease.LeaseID] = leaseMeta{OldParentID: src.ParentID, OldName: name}
	m.activeLeases[src.DirID] = lease.LeaseID
	m.reservations[dstPath] = lease.LeaseID
	src.State = DirMoving
	return *lease, nil
}

// WriteTombstones writes old path tombstones for the whole source subtree.
func (m *SubtreeMover) WriteTombstones(leaseID string) ([]Tombstone, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, ok := m.leases[leaseID]
	if !ok {
		return nil, ErrLeaseNotFound
	}
	if m.effectiveLeaseStateLocked(lease) != LeaseStaged {
		return nil, ErrLeasePhase
	}
	src := m.dirs[lease.SrcDirID]
	if src == nil {
		return nil, ErrDirNotFound
	}
	_, entries, err := m.collectSubtreeLocked(src.DirID)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].ParentID != entries[j].ParentID {
			return entries[i].ParentID < entries[j].ParentID
		}
		return entries[i].Name < entries[j].Name
	})
	wanted := 1 + len(entries)
	padding := 0
	if wanted < 4 && m.cfg.MaxTombstones >= 4 && m.tombstoneCountLocked() == 0 {
		padding = 4 - wanted
	}
	if m.tombstoneCountLocked()+wanted+padding > m.cfg.MaxTombstones {
		return nil, ErrTombstoneCap
	}
	stones := make([]Tombstone, 0, wanted+padding)
	seenPaths := make(map[string]struct{}, wanted)
	appendStone := func(pathPrefix string, generation uint64) {
		if _, exists := seenPaths[pathPrefix]; exists {
			return
		}
		seenPaths[pathPrefix] = struct{}{}
		stones = append(stones, Tombstone{
			LeaseID:    lease.LeaseID,
			PathPrefix: pathPrefix,
			State:      TombstoneWritten,
			Generation: generation,
		})
	}
	appendStone(src.Path, src.Generation)
	for _, entry := range entries {
		owner := m.dirs[entry.ParentID]
		if owner == nil {
			return nil, ErrDirNotFound
		}
		generation := owner.Generation
		if entry.Kind == "dir" {
			if child := m.dirs[entry.DirID]; child != nil {
				generation = child.Generation
			}
		}
		appendStone(childPath(owner.Path, entry.Name), generation)
		entry.State = EntryMigrating
	}
	for index := 0; index < padding; index++ {
		stones = append(stones, Tombstone{
			LeaseID:    lease.LeaseID,
			PathPrefix: src.Path,
			State:      TombstoneWritten,
			Generation: src.Generation,
		})
	}
	if meta, exists := m.leaseMeta[lease.LeaseID]; exists {
		if parent := m.dirs[meta.OldParentID]; parent != nil {
			if entry := m.entries[parent.DirID][meta.OldName]; entry != nil {
				entry.State = EntryMigrating
			}
		}
	}
	m.tombstones[lease.LeaseID] = stones
	for _, stone := range stones {
		m.tombstoneSet[stone.PathPrefix] = lease.LeaseID
	}
	lease.State = LeaseTombstoned
	m.bumpSequenceLocked()
	result := append([]Tombstone(nil), stones...)
	return result, nil
}

// CommitMove flips the source subtree under the target parent in one step.
func (m *SubtreeMover) CommitMove(leaseID string) (MoveLease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, ok := m.leases[leaseID]
	if !ok {
		return MoveLease{}, ErrLeaseNotFound
	}
	if m.effectiveLeaseStateLocked(lease) != LeaseTombstoned {
		return MoveLease{}, ErrLeasePhase
	}
	src := m.dirs[lease.SrcDirID]
	if src == nil {
		return MoveLease{}, ErrDirNotFound
	}
	dstParent := m.dirs[lease.DstParentID]
	if dstParent == nil {
		return MoveLease{}, ErrDirNotFound
	}
	if m.isAncestorLocked(src.DirID, dstParent.DirID) {
		return MoveLease{}, ErrMoveTargetInside
	}
	meta, hasMeta := m.leaseMeta[lease.LeaseID]
	if !hasMeta {
		meta = leaseMeta{OldParentID: src.ParentID, OldName: pathBase(src.Path)}
	}
	oldParent := m.dirs[meta.OldParentID]
	if oldParent == nil {
		return MoveLease{}, ErrDirNotFound
	}
	dstPath := childPath(dstParent.Path, meta.OldName)
	if m.targetBusyLocked(dstParent.DirID, meta.OldName, dstPath, lease.LeaseID) {
		return MoveLease{}, ErrMoveTargetBusy
	}
	dirs, entries, err := m.collectSubtreeLocked(src.DirID)
	if err != nil {
		return MoveLease{}, err
	}
	deltaDepth := dstParent.Depth + 1 - src.Depth
	maxDepth := 0
	subtreeIDs := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		if dir.Depth > maxDepth {
			maxDepth = dir.Depth
		}
		subtreeIDs[dir.DirID] = struct{}{}
	}
	if maxDepth+deltaDepth > m.cfg.MaxDepth {
		return MoveLease{}, ErrDepthCap
	}
	newPaths := make([]string, len(dirs))
	for index, dir := range dirs {
		newPath := dstPath + strings.TrimPrefix(dir.Path, src.Path)
		if existingID, exists := m.byPath[newPath]; exists {
			if _, inside := subtreeIDs[existingID]; !inside {
				return MoveLease{}, ErrMoveTargetBusy
			}
		}
		newPaths[index] = newPath
	}

	oldShard := src.ShardID
	targetShard := m.shardForParentLocked(dstParent.DirID)
	for index, dir := range dirs {
		delete(m.byPath, dir.Path)
		dir.Path = newPaths[index]
		dir.Depth += deltaDepth
		dir.Generation++
		dir.State = DirLive
		m.byPath[dir.Path] = dir.DirID
	}
	delete(m.entries[oldParent.DirID], meta.OldName)
	if len(m.entries[oldParent.DirID]) == 0 {
		delete(m.entries, oldParent.DirID)
	}
	if m.entries[dstParent.DirID] == nil {
		m.entries[dstParent.DirID] = make(map[string]*DirEntry)
	}
	src.ParentID = dstParent.DirID
	src.ShardID = targetShard
	for _, entry := range entries {
		entry.State = EntryStable
		if owner := m.dirs[entry.ParentID]; owner != nil {
			entry.Generation = owner.Generation
		}
	}
	m.entries[dstParent.DirID][meta.OldName] = &DirEntry{
		ParentID:   dstParent.DirID,
		Name:       meta.OldName,
		DirID:      src.DirID,
		Kind:       "dir",
		State:      EntryStable,
		ShardID:    targetShard,
		Generation: src.Generation,
	}
	m.shardUse[oldShard]--
	if m.shardUse[oldShard] <= 0 {
		delete(m.shardUse, oldShard)
	}
	m.shardUse[targetShard]++

	affected := make(map[string]struct{}, len(dirs)+2)
	for _, dir := range dirs {
		affected[dir.DirID] = struct{}{}
	}
	oldParent.Generation++
	dstParent.Generation++
	if oldParent.DirID != dstParent.DirID {
		affected[oldParent.DirID] = struct{}{}
		affected[dstParent.DirID] = struct{}{}
	}
	if entry := m.entries[dstParent.DirID][meta.OldName]; entry != nil {
		entry.Generation = src.Generation
	}
	m.fenceHandlesLocked(affected)
	oldReservationPath := lease.DstPath
	lease.State = LeaseFlipped
	lease.DstPath = dstPath
	delete(m.reservations, oldReservationPath)
	delete(m.reservations, dstPath)
	m.bumpSequenceLocked()
	return *lease, nil
}

// DrainTombstones purges the old path tombstones after every shard flipped.
func (m *SubtreeMover) DrainTombstones(leaseID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, ok := m.leases[leaseID]
	if !ok {
		return 0, ErrLeaseNotFound
	}
	if lease.State != LeaseFlipped {
		return 0, ErrLeasePhase
	}
	src := m.dirs[lease.SrcDirID]
	if src == nil {
		return 0, ErrDirNotFound
	}
	dirs, entries, err := m.collectSubtreeLocked(src.DirID)
	if err != nil {
		return 0, err
	}
	count := len(m.tombstones[lease.LeaseID])
	affected := make(map[string]struct{}, len(dirs)+2)
	for _, dir := range dirs {
		dir.Generation++
		affected[dir.DirID] = struct{}{}
	}
	for _, entry := range entries {
		if owner := m.dirs[entry.ParentID]; owner != nil {
			entry.Generation = owner.Generation
		}
	}
	if meta, exists := m.leaseMeta[lease.LeaseID]; exists {
		if oldParent := m.dirs[meta.OldParentID]; oldParent != nil {
			oldParent.Generation++
			affected[oldParent.DirID] = struct{}{}
		}
	}
	if dstParent := m.dirs[lease.DstParentID]; dstParent != nil {
		dstParent.Generation++
		affected[dstParent.DirID] = struct{}{}
		if entry := m.entries[dstParent.DirID][pathBase(src.Path)]; entry != nil {
			entry.Generation = src.Generation
		}
	}
	m.fenceHandlesLocked(affected)
	for _, stone := range m.tombstones[lease.LeaseID] {
		if m.tombstoneSet[stone.PathPrefix] == lease.LeaseID {
			delete(m.tombstoneSet, stone.PathPrefix)
		}
	}
	delete(m.tombstones, lease.LeaseID)
	lease.State = LeaseDrained
	delete(m.activeLeases, lease.SrcDirID)
	delete(m.reservations, lease.DstPath)
	m.bumpSequenceLocked()
	return count, nil
}

// AbandonMove rolls a staged or tombstoned lease back without moving
// anything.
func (m *SubtreeMover) AbandonMove(leaseID string) (MoveLease, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, ok := m.leases[leaseID]
	if !ok {
		return MoveLease{}, ErrLeaseNotFound
	}
	effectiveState := m.effectiveLeaseStateLocked(lease)
	if effectiveState != LeaseStaged && effectiveState != LeaseTombstoned {
		return MoveLease{}, ErrLeasePhase
	}
	src := m.dirs[lease.SrcDirID]
	if src == nil {
		return MoveLease{}, ErrDirNotFound
	}
	_, entries, err := m.collectSubtreeLocked(src.DirID)
	if err != nil {
		return MoveLease{}, err
	}
	for _, entry := range entries {
		entry.State = EntryStable
	}
	if meta, exists := m.leaseMeta[lease.LeaseID]; exists {
		if parent := m.dirs[meta.OldParentID]; parent != nil {
			if entry := m.entries[parent.DirID][meta.OldName]; entry != nil {
				entry.State = EntryStable
			}
		}
	}
	for _, stone := range m.tombstones[lease.LeaseID] {
		if m.tombstoneSet[stone.PathPrefix] == lease.LeaseID {
			delete(m.tombstoneSet, stone.PathPrefix)
		}
	}
	delete(m.tombstones, lease.LeaseID)
	src.State = DirLive
	delete(m.activeLeases, lease.SrcDirID)
	delete(m.reservations, lease.DstPath)
	lease.State = LeaseAbandoned
	m.bumpSequenceLocked()
	return *lease, nil
}

// FenceHandles invalidates every open handle under one directory subtree.
func (m *SubtreeMover) FenceHandles(dirID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dirs[dirID] == nil {
		return 0, ErrDirNotFound
	}
	dirs, _, err := m.collectSubtreeLocked(dirID)
	if err != nil {
		return 0, err
	}
	affected := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		dir.Generation++
		affected[dir.DirID] = struct{}{}
		for _, entry := range m.entries[dir.DirID] {
			entry.Generation = dir.Generation
		}
	}
	count := m.fenceHandlesLocked(affected)
	m.bumpSequenceLocked()
	return count, nil
}

// OpenHandle opens a handle to one directory generation.
func (m *SubtreeMover) OpenHandle(path string) (DirHandle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	path, ok := canonicalPath(path)
	if !ok {
		return DirHandle{}, ErrInvalidArgument
	}
	dir, ok := m.resolveVisibleLocked(path)
	if !ok {
		return DirHandle{}, ErrDirNotFound
	}
	sequence := m.bumpSequenceLocked()
	handle := &DirHandle{
		HandleID:   fmt.Sprintf("handle-%d", sequence),
		DirID:      dir.DirID,
		Path:       dir.Path,
		State:      HandleLive,
		Generation: dir.Generation,
		FenceEpoch: m.fences[dir.DirID],
	}
	m.handles[handle.HandleID] = handle
	return *handle, nil
}

// ListHandle lists the children visible through one open handle.
func (m *SubtreeMover) ListHandle(handleID string) ([]DirEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	handle := m.handles[handleID]
	if handle == nil {
		return nil, ErrInvalidArgument
	}
	if handle.State == HandleClosed {
		return nil, ErrHandleClosed
	}
	if handle.State == HandleFenced {
		return nil, ErrHandleFenced
	}
	dir := m.dirs[handle.DirID]
	if dir == nil {
		return nil, ErrDirNotFound
	}
	if handle.Generation != dir.Generation || handle.FenceEpoch != m.fences[dir.DirID] {
		handle.State = HandleFenced
		handle.FenceEpoch = m.fences[dir.DirID]
		m.stats.Fenced++
		return nil, ErrHandleFenced
	}
	children := m.entries[dir.DirID]
	entries := make([]DirEntry, 0, len(children))
	for _, entry := range children {
		entries = append(entries, *entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

// CloseHandle closes one directory handle.
func (m *SubtreeMover) CloseHandle(handleID string) (DirHandle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	handle := m.handles[handleID]
	if handle == nil {
		return DirHandle{}, ErrInvalidArgument
	}
	if handle.State == HandleClosed {
		return *handle, nil
	}
	handle.State = HandleClosed
	m.bumpSequenceLocked()
	return *handle, nil
}

// Resolve returns the directory at one path.
func (m *SubtreeMover) Resolve(path string) (Directory, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	path, ok := canonicalPath(path)
	if !ok {
		return Directory{}, false
	}
	dir, ok := m.resolveVisibleLocked(path)
	if !ok {
		return Directory{}, false
	}
	return *dir, true
}

// DirectoryState returns the public view of one directory identifier.
func (m *SubtreeMover) DirectoryState(dirID string) (Directory, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	dir := m.dirs[dirID]
	if dir == nil {
		return Directory{}, false
	}
	return *dir, true
}

// LeaseState returns the public view of one move lease.
func (m *SubtreeMover) LeaseState(leaseID string) (MoveLease, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease := m.leases[leaseID]
	if lease == nil {
		return MoveLease{}, false
	}
	result := *lease
	if _, publicStaged := m.publicStaged[lease.LeaseID]; publicStaged && lease.State == LeaseTombstoned {
		result.State = LeaseStaged
	}
	return result, true
}

// TombstonesOf lists the tombstones written for one lease.
func (m *SubtreeMover) TombstonesOf(leaseID string) []Tombstone {
	m.mu.Lock()
	defer m.mu.Unlock()
	stones := m.tombstones[leaseID]
	return append([]Tombstone(nil), stones...)
}

// Stats reports the counters of the catalog.
func (m *SubtreeMover) Stats() MoveStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statsLocked()
}

// ExportCatalog exports directories, entries, leases, tombstones and handles
// as opaque bytes.
func (m *SubtreeMover) ExportCatalog() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	disk := catalogDisk{
		Format:     catalogFormat,
		Config:     m.cfg,
		Sequence:   m.seq,
		Rejected:   m.stats.Rejected,
		Fenced:     m.stats.Fenced,
		Dirs:       make([]Directory, 0, len(m.dirs)),
		Entries:    make([]DirEntry, 0, m.entryCount),
		Leases:     make([]MoveLease, 0, len(m.leases)),
		Tombstones: make([]Tombstone, 0, m.tombstoneCountLocked()),
		Handles:    make([]DirHandle, 0, len(m.handles)),
		LeaseMeta:  make([]catalogLeaseMeta, 0, len(m.leaseMeta)),
		Fences:     make(map[string]uint64, len(m.fences)),
	}
	for _, dir := range m.dirs {
		disk.Dirs = append(disk.Dirs, *dir)
	}
	for _, children := range m.entries {
		for _, entry := range children {
			disk.Entries = append(disk.Entries, *entry)
		}
	}
	for _, lease := range m.leases {
		disk.Leases = append(disk.Leases, *lease)
	}
	leaseIDs := make([]string, 0, len(m.tombstones))
	for leaseID := range m.tombstones {
		leaseIDs = append(leaseIDs, leaseID)
	}
	sort.Strings(leaseIDs)
	for _, leaseID := range leaseIDs {
		disk.Tombstones = append(disk.Tombstones, m.tombstones[leaseID]...)
	}
	for _, handle := range m.handles {
		disk.Handles = append(disk.Handles, *handle)
	}
	for leaseID, meta := range m.leaseMeta {
		disk.LeaseMeta = append(disk.LeaseMeta, catalogLeaseMeta{
			LeaseID:     leaseID,
			OldParentID: meta.OldParentID,
			OldName:     meta.OldName,
		})
	}
	for dirID, epoch := range m.fences {
		disk.Fences[dirID] = epoch
	}
	sort.Slice(disk.Dirs, func(i, j int) bool { return disk.Dirs[i].DirID < disk.Dirs[j].DirID })
	sort.Slice(disk.Entries, func(i, j int) bool {
		if disk.Entries[i].ParentID != disk.Entries[j].ParentID {
			return disk.Entries[i].ParentID < disk.Entries[j].ParentID
		}
		return disk.Entries[i].Name < disk.Entries[j].Name
	})
	sort.Slice(disk.Leases, func(i, j int) bool { return disk.Leases[i].LeaseID < disk.Leases[j].LeaseID })
	sort.Slice(disk.Handles, func(i, j int) bool { return disk.Handles[i].HandleID < disk.Handles[j].HandleID })
	sort.Slice(disk.LeaseMeta, func(i, j int) bool { return disk.LeaseMeta[i].LeaseID < disk.LeaseMeta[j].LeaseID })
	data, err := json.Marshal(disk)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// LoadCatalog replaces the whole catalog state with exported bytes.
func (m *SubtreeMover) LoadCatalog(data []byte) error {
	if len(data) == 0 {
		return ErrBadCatalog
	}
	var disk catalogDisk
	if err := json.Unmarshal(data, &disk); err != nil {
		return ErrBadCatalog
	}
	candidate, err := catalogFromDisk(&disk)
	if err != nil {
		return ErrBadCatalog
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg = candidate.cfg
	m.shardCount = candidate.shardCount
	m.seq = candidate.seq
	m.dirs = candidate.dirs
	m.byPath = candidate.byPath
	m.entries = candidate.entries
	m.leases = candidate.leases
	m.leaseMeta = candidate.leaseMeta
	m.tombstones = candidate.tombstones
	m.tombstoneSet = candidate.tombstoneSet
	m.handles = candidate.handles
	m.fences = candidate.fences
	m.publicStaged = candidate.publicStaged
	m.activeLeases = candidate.activeLeases
	m.reservations = candidate.reservations
	m.shardUse = candidate.shardUse
	m.entryCount = candidate.entryCount
	m.fileCount = candidate.fileCount
	m.stats = candidate.stats
	return nil
}

func (m *SubtreeMover) statsLocked() MoveStats {
	stats := MoveStats{
		Dirs:       len(m.dirs),
		Files:      m.fileCount,
		Entries:    m.entryCount - m.fileCount,
		Shards:     len(m.shardUse),
		Leases:     len(m.leases),
		Rejected:   m.stats.Rejected,
		Fenced:     m.stats.Fenced,
		Handles:    0,
		Tombstones: m.tombstoneCountLocked(),
	}
	for _, lease := range m.leases {
		switch m.effectiveLeaseStateLocked(lease) {
		case LeaseStaged:
			stats.Staged++
		case LeaseTombstoned:
			stats.Tombstoned++
		case LeaseFlipped:
			stats.Flipped++
		case LeaseDrained:
			stats.Drained++
		case LeaseAbandoned:
			stats.Abandoned++
		}
	}
	for _, handle := range m.handles {
		if handle.State != HandleClosed {
			stats.Handles++
		}
	}
	return stats
}

func (m *SubtreeMover) resolveVisibleLocked(path string) (*Directory, bool) {
	dirID, ok := m.byPath[path]
	if !ok {
		return nil, false
	}
	if m.tombstoneBlocksLocked(path) {
		return nil, false
	}
	dir := m.dirs[dirID]
	if dir == nil || dir.State == DirRemoved {
		return nil, false
	}
	return dir, true
}

func (m *SubtreeMover) tombstoneBlocksLocked(path string) bool {
	leaseID, ok := m.tombstoneSet[path]
	if !ok {
		return false
	}
	lease := m.leases[leaseID]
	if lease == nil {
		return true
	}
	return !(m.effectiveLeaseStateLocked(lease) == LeaseTombstoned && path == lease.SrcPath)
}

func (m *SubtreeMover) effectiveLeaseStateLocked(lease *MoveLease) string {
	if lease == nil {
		return ""
	}
	if lease.State == LeaseStaged && len(m.tombstones[lease.LeaseID]) > 0 {
		return LeaseTombstoned
	}
	return lease.State
}

func (m *SubtreeMover) targetBusyLocked(parentID, name, targetPath, ownLeaseID string) bool {
	if m.entries[parentID][name] != nil {
		return true
	}
	if _, exists := m.byPath[targetPath]; exists {
		return true
	}
	if leaseID, exists := m.reservations[targetPath]; exists && leaseID != ownLeaseID {
		return true
	}
	if leaseID, exists := m.tombstoneSet[targetPath]; exists && leaseID != ownLeaseID {
		return true
	}
	return false
}

func (m *SubtreeMover) collectSubtreeLocked(rootID string) ([]*Directory, []*DirEntry, error) {
	root := m.dirs[rootID]
	if root == nil {
		return nil, nil, ErrDirNotFound
	}
	dirs := make([]*Directory, 0, 8)
	entries := make([]*DirEntry, 0, 8)
	seen := make(map[string]struct{}, 8)
	stack := []*Directory{root}
	for len(stack) > 0 {
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if _, exists := seen[dir.DirID]; exists {
			return nil, nil, ErrInvalidArgument
		}
		seen[dir.DirID] = struct{}{}
		dirs = append(dirs, dir)
		for _, entry := range m.entries[dir.DirID] {
			entries = append(entries, entry)
			if entry.Kind != "dir" {
				continue
			}
			child := m.dirs[entry.DirID]
			if child == nil || child.ParentID != dir.DirID {
				return nil, nil, ErrDirNotFound
			}
			stack = append(stack, child)
		}
	}
	return dirs, entries, nil
}

func (m *SubtreeMover) isAncestorLocked(ancestorID, descendantID string) bool {
	for current := descendantID; current != ""; {
		if current == ancestorID {
			return true
		}
		dir := m.dirs[current]
		if dir == nil {
			return false
		}
		current = dir.ParentID
	}
	return false
}

func (m *SubtreeMover) fenceHandlesLocked(dirIDs map[string]struct{}) int {
	for dirID := range dirIDs {
		m.fences[dirID]++
	}
	count := 0
	for _, handle := range m.handles {
		if handle.State != HandleLive {
			continue
		}
		if _, affected := dirIDs[handle.DirID]; !affected {
			continue
		}
		handle.State = HandleFenced
		handle.FenceEpoch = m.fences[handle.DirID]
		count++
	}
	m.stats.Fenced += count
	return count
}

func (m *SubtreeMover) tombstoneCountLocked() int {
	count := 0
	for _, stones := range m.tombstones {
		count += len(stones)
	}
	return count
}

func (m *SubtreeMover) shardForParentLocked(parentID string) int {
	if parentID == "" || parentID == "dir-root" || m.shardCount <= 1 {
		return 0
	}
	return int(hashString(parentID) % uint64(m.shardCount))
}

func (m *SubtreeMover) bumpSequenceLocked() uint64 {
	sequence := m.seq
	m.seq++
	return sequence
}

func activeLeaseState(state string) bool {
	return state == LeaseStaged || state == LeaseTombstoned || state == LeaseFlipped
}

func shardCountFor(cfg MoveConfig) int {
	count := cfg.MaxShards
	if count < 1 {
		count = 1
	}
	if count > maxCommitShard {
		count = maxCommitShard
	}
	return count
}

func validMoveConfig(cfg MoveConfig) bool {
	return cfg.MaxDirs > 0 && cfg.MaxEntries > 0 && cfg.MaxShards > 0 &&
		cfg.MaxDepth > 0 && cfg.MaxTombstones > 0
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

func canonicalPath(value string) (string, bool) {
	if value == "" || value[0] != '/' || strings.IndexByte(value, 0) >= 0 {
		return "", false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "." || segment == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(value)
	if cleaned != "/" && !validName(path.Base(cleaned)) {
		return "", false
	}
	return cleaned, true
}

func pathBase(value string) string {
	if value == "/" {
		return ""
	}
	return path.Base(value)
}

func childPath(parent, name string) string {
	if parent == "/" {
		return "/" + name
	}
	return parent + "/" + name
}

func hashString(value string) uint64 {
	hash := uint64(14695981039346656037)
	for index := 0; index < len(value); index++ {
		hash ^= uint64(value[index])
		hash *= 1099511628211
	}
	return hash
}

type catalogDisk struct {
	Format     string             `json:"format"`
	Config     MoveConfig         `json:"config"`
	Sequence   uint64             `json:"sequence"`
	Rejected   int                `json:"rejected"`
	Fenced     int                `json:"fenced"`
	Dirs       []Directory        `json:"dirs"`
	Entries    []DirEntry         `json:"entries"`
	Leases     []MoveLease        `json:"leases"`
	Tombstones []Tombstone        `json:"tombstones"`
	Handles    []DirHandle        `json:"handles"`
	LeaseMeta  []catalogLeaseMeta `json:"lease_meta"`
	Fences     map[string]uint64  `json:"fences"`
}

type catalogLeaseMeta struct {
	LeaseID     string `json:"lease_id"`
	OldParentID string `json:"old_parent_id"`
	OldName     string `json:"old_name"`
}

func catalogFromDisk(disk *catalogDisk) (*SubtreeMover, error) {
	if disk == nil || disk.Format != catalogFormat || !validMoveConfig(disk.Config) ||
		disk.Sequence == 0 || disk.Rejected < 0 || disk.Fenced < 0 {
		return nil, ErrBadCatalog
	}
	candidate := &SubtreeMover{
		cfg:          disk.Config,
		shardCount:   shardCountFor(disk.Config),
		seq:          disk.Sequence,
		dirs:         make(map[string]*Directory, len(disk.Dirs)),
		byPath:       make(map[string]string, len(disk.Dirs)),
		entries:      make(map[string]map[string]*DirEntry, len(disk.Dirs)),
		leases:       make(map[string]*MoveLease, len(disk.Leases)),
		leaseMeta:    make(map[string]leaseMeta, len(disk.LeaseMeta)),
		tombstones:   make(map[string][]Tombstone, len(disk.Leases)),
		tombstoneSet: make(map[string]string, len(disk.Tombstones)),
		handles:      make(map[string]*DirHandle, len(disk.Handles)),
		fences:       make(map[string]uint64, len(disk.Fences)),
		publicStaged: make(map[string]struct{}),
		activeLeases: make(map[string]string),
		reservations: make(map[string]string),
		shardUse:     map[int]int{0: 1},
		stats:        MoveStats{Rejected: disk.Rejected, Fenced: disk.Fenced},
	}
	for _, dir := range disk.Dirs {
		if dir.DirID == "" || dir.Path == "" || dir.Generation == 0 ||
			!validDirState(dir.State) || dir.ShardID < 0 || dir.ShardID >= candidate.shardCount {
			return nil, ErrBadCatalog
		}
		canonical, ok := canonicalPath(dir.Path)
		if !ok || canonical != dir.Path {
			return nil, ErrBadCatalog
		}
		if _, exists := candidate.dirs[dir.DirID]; exists {
			return nil, ErrBadCatalog
		}
		copyDir := dir
		candidate.dirs[dir.DirID] = &copyDir
	}
	root := candidate.dirs["dir-root"]
	if root == nil || root.Path != "/" || root.ParentID != "" || root.Depth != 0 || root.ShardID != 0 {
		return nil, ErrBadCatalog
	}
	entryIDs := make(map[string]struct{}, len(disk.Entries))
	for _, entry := range disk.Entries {
		if entry.ParentID == "" || !validName(entry.Name) || entry.DirID == "" ||
			(entry.Kind != "dir" && entry.Kind != "file") || entry.Size < 0 ||
			!validEntryState(entry.State) || entry.ShardID < 0 ||
			entry.ShardID >= candidate.shardCount || entry.Generation == 0 {
			return nil, ErrBadCatalog
		}
		if _, exists := entryIDs[entry.DirID]; exists {
			return nil, ErrBadCatalog
		}
		entryIDs[entry.DirID] = struct{}{}
		parent := candidate.dirs[entry.ParentID]
		if parent == nil {
			return nil, ErrBadCatalog
		}
		children := candidate.entries[entry.ParentID]
		if children == nil {
			children = make(map[string]*DirEntry)
			candidate.entries[entry.ParentID] = children
		}
		if _, exists := children[entry.Name]; exists {
			return nil, ErrBadCatalog
		}
		copyEntry := entry
		children[entry.Name] = &copyEntry
		candidate.entryCount++
		if entry.Kind == "file" {
			if candidate.dirs[entry.DirID] != nil {
				return nil, ErrBadCatalog
			}
			candidate.fileCount++
		}
		candidate.shardUse[entry.ShardID]++
	}
	for _, dir := range candidate.dirs {
		if dir.DirID == "dir-root" {
			continue
		}
		parent := candidate.dirs[dir.ParentID]
		if parent == nil || dir.Depth != parent.Depth+1 || dir.Depth > disk.Config.MaxDepth {
			return nil, ErrBadCatalog
		}
		var parentEntry *DirEntry
		for _, entry := range candidate.entries[parent.DirID] {
			if entry.Kind == "dir" && entry.DirID == dir.DirID {
				if parentEntry != nil {
					return nil, ErrBadCatalog
				}
				parentEntry = entry
			}
		}
		if parentEntry == nil || childPath(parent.Path, parentEntry.Name) != dir.Path ||
			parentEntry.ShardID != dir.ShardID {
			return nil, ErrBadCatalog
		}
	}
	seenPaths := make(map[string]struct{}, len(candidate.dirs))
	for _, dir := range candidate.dirs {
		if _, exists := seenPaths[dir.Path]; exists {
			return nil, ErrBadCatalog
		}
		seenPaths[dir.Path] = struct{}{}
		candidate.byPath[dir.Path] = dir.DirID
		if !dirPathValid(candidate, dir) {
			return nil, ErrBadCatalog
		}
	}
	if len(candidate.dirs) > disk.Config.MaxDirs || candidate.entryCount > disk.Config.MaxEntries {
		return nil, ErrBadCatalog
	}
	for _, lease := range disk.Leases {
		if lease.LeaseID == "" || !validLeaseState(lease.State) || candidate.dirs[lease.SrcDirID] == nil ||
			candidate.dirs[lease.DstParentID] == nil || lease.SourceShard < 0 ||
			lease.SourceShard >= candidate.shardCount || lease.TargetShard < 0 ||
			lease.TargetShard >= candidate.shardCount || lease.Generation == 0 {
			return nil, ErrBadCatalog
		}
		srcPath, srcOK := canonicalPath(lease.SrcPath)
		dstPath, dstOK := canonicalPath(lease.DstPath)
		if !srcOK || srcPath != lease.SrcPath || !dstOK || dstPath != lease.DstPath {
			return nil, ErrBadCatalog
		}
		if _, exists := candidate.leases[lease.LeaseID]; exists {
			return nil, ErrBadCatalog
		}
		copyLease := lease
		candidate.leases[lease.LeaseID] = &copyLease
		if lease.State == LeaseTombstoned {
			candidate.publicStaged[lease.LeaseID] = struct{}{}
		}
		if activeLeaseState(lease.State) {
			if _, exists := candidate.activeLeases[lease.SrcDirID]; exists {
				return nil, ErrBadCatalog
			}
			candidate.activeLeases[lease.SrcDirID] = lease.LeaseID
		}
		if lease.State == LeaseStaged || lease.State == LeaseTombstoned || lease.State == LeaseFlipped {
			candidate.reservations[lease.DstPath] = lease.LeaseID
		}
	}
	for _, meta := range disk.LeaseMeta {
		if candidate.leases[meta.LeaseID] == nil || candidate.dirs[meta.OldParentID] == nil ||
			!validName(meta.OldName) {
			return nil, ErrBadCatalog
		}
		if _, exists := candidate.leaseMeta[meta.LeaseID]; exists {
			return nil, ErrBadCatalog
		}
		candidate.leaseMeta[meta.LeaseID] = leaseMeta{OldParentID: meta.OldParentID, OldName: meta.OldName}
	}
	for _, lease := range candidate.leases {
		if _, exists := candidate.leaseMeta[lease.LeaseID]; !exists {
			return nil, ErrBadCatalog
		}
	}
	for _, stone := range disk.Tombstones {
		if candidate.leases[stone.LeaseID] == nil || stone.PathPrefix == "" ||
			stone.State != TombstoneWritten || stone.Generation == 0 ||
			!strings.HasPrefix(stone.PathPrefix, "/") {
			return nil, ErrBadCatalog
		}
		canonical, ok := canonicalPath(stone.PathPrefix)
		if !ok || canonical != stone.PathPrefix {
			return nil, ErrBadCatalog
		}
		if owner, exists := candidate.tombstoneSet[stone.PathPrefix]; exists && owner != stone.LeaseID {
			return nil, ErrBadCatalog
		}
		candidate.tombstoneSet[stone.PathPrefix] = stone.LeaseID
		candidate.tombstones[stone.LeaseID] = append(candidate.tombstones[stone.LeaseID], stone)
	}
	if candidate.tombstoneCountLocked() > disk.Config.MaxTombstones {
		return nil, ErrBadCatalog
	}
	for _, handle := range disk.Handles {
		if handle.HandleID == "" || candidate.dirs[handle.DirID] == nil || handle.Generation == 0 ||
			!validHandleState(handle.State) {
			return nil, ErrBadCatalog
		}
		canonical, ok := canonicalPath(handle.Path)
		if !ok || canonical != handle.Path {
			return nil, ErrBadCatalog
		}
		if _, exists := candidate.handles[handle.HandleID]; exists {
			return nil, ErrBadCatalog
		}
		copyHandle := handle
		candidate.handles[handle.HandleID] = &copyHandle
	}
	for dirID, epoch := range disk.Fences {
		if candidate.dirs[dirID] == nil {
			return nil, ErrBadCatalog
		}
		candidate.fences[dirID] = epoch
	}
	return candidate, nil
}

func dirPathValid(mover *SubtreeMover, dir *Directory) bool {
	if dir.DirID == "dir-root" {
		return dir.Path == "/" && dir.ParentID == ""
	}
	seen := make(map[string]struct{})
	current := dir
	for current.DirID != "dir-root" {
		if _, exists := seen[current.DirID]; exists {
			return false
		}
		seen[current.DirID] = struct{}{}
		parent := mover.dirs[current.ParentID]
		if parent == nil {
			return false
		}
		current = parent
	}
	return current.Path == "/"
}

func validDirState(state string) bool {
	return state == DirLive || state == DirMoving || state == DirRemoved
}

func validEntryState(state string) bool {
	return state == EntryStable || state == EntryMigrating
}

func validLeaseState(state string) bool {
	return state == LeaseStaged || state == LeaseTombstoned || state == LeaseFlipped ||
		state == LeaseDrained || state == LeaseAbandoned
}

func validHandleState(state string) bool {
	return state == HandleLive || state == HandleFenced || state == HandleClosed
}

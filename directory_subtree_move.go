package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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

// SubtreeMover stages subtree reparenting as a move lease, writes tombstones
// for the old paths, flips the catalog shard pointers and fences handles
// that still reference the pre-move generation.
type SubtreeMover struct {
	cfg        MoveConfig
	mu         sync.Mutex
	seq        uint64
	dirs       map[string]*Directory
	byPath     map[string]string
	entries    map[string]map[string]*DirEntry
	leases     map[string]*MoveLease
	tombstones map[string][]Tombstone
	handles    map[string]*DirHandle
	stats      MoveStats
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
		cfg:        cfg,
		seq:        1,
		dirs:       map[string]*Directory{root.DirID: root},
		byPath:     map[string]string{root.Path: root.DirID},
		entries:    make(map[string]map[string]*DirEntry),
		leases:     make(map[string]*MoveLease),
		tombstones: make(map[string][]Tombstone),
		handles:    make(map[string]*DirHandle),
	}
}

// ApplyLimits replaces the bounds of the catalog.
func (m *SubtreeMover) ApplyLimits(cfg MoveConfig) error {
	return errNotImplemented
}

// Limits returns the bounds the catalog was built with.
func (m *SubtreeMover) Limits() MoveConfig {
	return m.cfg
}

// Sequence reports the next logical sequence number.
func (m *SubtreeMover) Sequence() uint64 {
	return 0
}

// CreateDirectory creates one directory under an existing parent path.
func (m *SubtreeMover) CreateDirectory(parentPath, name string) (Directory, error) {
	return Directory{}, errNotImplemented
}

// CreateFile binds one file entry under an existing directory.
func (m *SubtreeMover) CreateFile(parentPath, name string, size int64) (DirEntry, error) {
	return DirEntry{}, errNotImplemented
}

// StageMove offers a move lease for one source subtree and records the target
// parent without changing parent links yet.
func (m *SubtreeMover) StageMove(srcPath, dstParentPath string) (MoveLease, error) {
	return MoveLease{}, errNotImplemented
}

// WriteTombstones writes old path tombstones for the whole source subtree.
func (m *SubtreeMover) WriteTombstones(leaseID string) ([]Tombstone, error) {
	return nil, errNotImplemented
}

// CommitMove flips the source subtree under the target parent in one step.
func (m *SubtreeMover) CommitMove(leaseID string) (MoveLease, error) {
	return MoveLease{}, errNotImplemented
}

// DrainTombstones purges the old path tombstones after every shard flipped.
func (m *SubtreeMover) DrainTombstones(leaseID string) (int, error) {
	return 0, errNotImplemented
}

// AbandonMove rolls a staged or tombstoned lease back without moving
// anything.
func (m *SubtreeMover) AbandonMove(leaseID string) (MoveLease, error) {
	return MoveLease{}, errNotImplemented
}

// FenceHandles invalidates every open handle under one directory subtree.
func (m *SubtreeMover) FenceHandles(dirID string) (int, error) {
	return 0, errNotImplemented
}

// OpenHandle opens a handle to one directory generation.
func (m *SubtreeMover) OpenHandle(path string) (DirHandle, error) {
	return DirHandle{}, errNotImplemented
}

// ListHandle lists the children visible through one open handle.
func (m *SubtreeMover) ListHandle(handleID string) ([]DirEntry, error) {
	return nil, errNotImplemented
}

// CloseHandle closes one directory handle.
func (m *SubtreeMover) CloseHandle(handleID string) (DirHandle, error) {
	return DirHandle{}, errNotImplemented
}

// Resolve returns the directory at one path.
func (m *SubtreeMover) Resolve(path string) (Directory, bool) {
	return Directory{}, false
}

// DirectoryState returns the public view of one directory identifier.
func (m *SubtreeMover) DirectoryState(dirID string) (Directory, bool) {
	return Directory{}, false
}

// LeaseState returns the public view of one move lease.
func (m *SubtreeMover) LeaseState(leaseID string) (MoveLease, bool) {
	return MoveLease{}, false
}

// TombstonesOf lists the tombstones written for one lease.
func (m *SubtreeMover) TombstonesOf(leaseID string) []Tombstone {
	return nil
}

// Stats reports the counters of the catalog.
func (m *SubtreeMover) Stats() MoveStats {
	return MoveStats{}
}

// ExportCatalog exports directories, entries, leases, tombstones and handles
// as opaque bytes.
func (m *SubtreeMover) ExportCatalog() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadCatalog replaces the whole catalog state with exported bytes.
func (m *SubtreeMover) LoadCatalog(data []byte) error {
	return errNotImplemented
}

// validMoveConfig reports whether the bounds are usable.
func validMoveConfig(cfg MoveConfig) bool {
	return cfg.MaxDirs > 0 && cfg.MaxEntries > 0 && cfg.MaxShards > 0 &&
		cfg.MaxDepth > 0 && cfg.MaxTombstones > 0
}

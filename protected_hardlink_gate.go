package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while judging and creating hard links.
var (
	ErrInvalidRequest   = errors.New("invalid link request")
	ErrDirExists        = errors.New("directory name already exists")
	ErrDirNotFound      = errors.New("directory not found")
	ErrInodeExists      = errors.New("inode name already exists")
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

// ProtectedHardlinkGate owns inodes, directories and directory entries and
// decides whether one hard link may be created.
type ProtectedHardlinkGate struct {
	cfg LinkConfig

	mu sync.Mutex
}

// NewProtectedHardlinkGate builds an empty gate with the given bounds.
func NewProtectedHardlinkGate(cfg LinkConfig) *ProtectedHardlinkGate {
	return &ProtectedHardlinkGate{cfg: cfg}
}

// Config returns the bounds the gate was built with.
func (g *ProtectedHardlinkGate) Config() LinkConfig {
	return g.cfg
}

// CreateDirectory registers one directory with its sticky bit and filesystem.
func (g *ProtectedHardlinkGate) CreateDirectory(name string, owner uint32, mode uint32, sticky bool, fs string) (DirID, error) {
	return 0, errNotImplemented
}

// CreateInode registers one regular file inode.
func (g *ProtectedHardlinkGate) CreateInode(name string, owner uint32, mode uint32, fs string) (InodeID, error) {
	return 0, errNotImplemented
}

// Link judges the caller against the target and creates one directory entry.
func (g *ProtectedHardlinkGate) Link(dir DirID, target InodeID, name string, caller Credential) error {
	return errNotImplemented
}

// Remove deletes one directory entry after the sticky directory judgement.
func (g *ProtectedHardlinkGate) Remove(dir DirID, name string, caller Credential) error {
	return errNotImplemented
}

// Rename moves one directory entry after the sticky directory judgement.
func (g *ProtectedHardlinkGate) Rename(dir DirID, oldName, newName string, caller Credential) error {
	return errNotImplemented
}

// Lookup returns the inode referenced by one directory entry.
func (g *ProtectedHardlinkGate) Lookup(dir DirID, name string) (InodeInfo, error) {
	return InodeInfo{}, errNotImplemented
}

// Stat returns the recorded state of one inode.
func (g *ProtectedHardlinkGate) Stat(inode InodeID) (InodeInfo, error) {
	return InodeInfo{}, errNotImplemented
}

// SetMode replaces the permission bits of one inode and advances its
// generation.
func (g *ProtectedHardlinkGate) SetMode(inode InodeID, mode uint32) error {
	return errNotImplemented
}

// SetOwner replaces the owner of one inode and advances its generation.
func (g *ProtectedHardlinkGate) SetOwner(inode InodeID, owner uint32) error {
	return errNotImplemented
}

// Stats reports inode, directory, entry and rejection counters.
func (g *ProtectedHardlinkGate) Stats() LinkStats {
	return LinkStats{}
}

// Snapshot exports inodes, directories, entries and counters.
func (g *ProtectedHardlinkGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *ProtectedHardlinkGate) Restore(data []byte) error {
	return errNotImplemented
}

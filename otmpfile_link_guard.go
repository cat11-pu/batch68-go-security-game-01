package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while creating anonymous files and linking them into a
// directory.
var (
	ErrInvalidPath        = errors.New("invalid directory path")
	ErrInvalidOwner       = errors.New("invalid owner")
	ErrDirExists          = errors.New("directory already registered")
	ErrDirNotFound        = errors.New("directory not found")
	ErrDirBudget          = errors.New("directory budget exceeded")
	ErrInvalidMode        = errors.New("invalid mode bits")
	ErrInvalidMask        = errors.New("invalid creation mask")
	ErrFileNotFound       = errors.New("anonymous file not found")
	ErrFileBudget         = errors.New("anonymous file budget exceeded")
	ErrBytesBudget        = errors.New("write byte budget exceeded")
	ErrGenerationMismatch = errors.New("anonymous file generation mismatch")
	ErrCrossDirectory     = errors.New("link target is in another directory")
	ErrInvalidName        = errors.New("invalid link name")
	ErrNameExists         = errors.New("directory entry already exists")
	ErrPermission         = errors.New("directory or file permission denied")
	ErrLinkBudget         = errors.New("link attempt budget exceeded")
	ErrAlreadyNamed       = errors.New("anonymous file is already named")
	ErrBadToken           = errors.New("descriptor token not found")
	ErrBadSnapshot        = errors.New("malformed anonymous file snapshot")
)

// AnonFile is one unnamed file before or after its link.
type AnonFile struct {
	ID              string
	Dir             string
	Owner           string
	Mode            uint32
	Generation      uint64
	LinkCount       int
	Bytes           int64
	Digest          string
	Named           bool
	Name            string
	OpenDescriptors int
	LinkAttempts    int
	Removed         bool
}

// LinkRequest asks the guard to link one anonymous file under a name.
type LinkRequest struct {
	FileID     string
	Dir        string
	Name       string
	Owner      string
	Generation uint64
}

// LinkResult reports one completed link.
type LinkResult struct {
	FileID     string
	Path       string
	Name       string
	Mode       uint32
	Generation uint64
}

// OtmpConfig carries the bounds used by the guard.
type OtmpConfig struct {
	MaxBytes        int64
	MaxFiles        int
	MaxLinkAttempts int
	MaxNameLen      int
	MaxDirs         int
}

// OtmpStats reports counters for the whole guard.
type OtmpStats struct {
	Dirs         int
	Files        int
	Anonymous    int
	Named        int
	Reclaimed    int
	LinkAttempts int
	LinkRejected int
	Bytes        int64
}

// OtmpfileLinkGuard owns registered directories, anonymous files and the
// directory entry table.
type OtmpfileLinkGuard struct {
	cfg OtmpConfig
	mu  sync.Mutex
}

// NewOtmpfileLinkGuard builds an empty guard with the given bounds.
func NewOtmpfileLinkGuard(cfg OtmpConfig) *OtmpfileLinkGuard {
	return &OtmpfileLinkGuard{cfg: cfg}
}

// Config returns the resolved bounds.
func (g *OtmpfileLinkGuard) Config() OtmpConfig {
	return g.cfg
}

// RegisterDir registers one directory with its owner and mode.
func (g *OtmpfileLinkGuard) RegisterDir(path string, mode uint32, owner string) error {
	return errNotImplemented
}

// SetUmask replaces the process creation mask.
func (g *OtmpfileLinkGuard) SetUmask(mask uint32) error {
	return errNotImplemented
}

// CreateAnon creates one anonymous file in a registered directory.
func (g *OtmpfileLinkGuard) CreateAnon(dir string, mode uint32, owner string) (AnonFile, error) {
	return AnonFile{}, errNotImplemented
}

// Write appends bytes to an anonymous or named file.
func (g *OtmpfileLinkGuard) Write(id string, data []byte) (AnonFile, error) {
	return AnonFile{}, errNotImplemented
}

// OpenDescriptor opens one more descriptor on a file.
func (g *OtmpfileLinkGuard) OpenDescriptor(id string) (int, error) {
	return 0, errNotImplemented
}

// CloseDescriptor closes one descriptor and reclaims unnamed files.
func (g *OtmpfileLinkGuard) CloseDescriptor(id string, token int) (AnonFile, error) {
	return AnonFile{}, errNotImplemented
}

// Link publishes one anonymous file under a name in its own directory.
func (g *OtmpfileLinkGuard) Link(req LinkRequest) (LinkResult, error) {
	return LinkResult{}, errNotImplemented
}

// Lookup resolves one directory entry to a file.
func (g *OtmpfileLinkGuard) Lookup(dir, name string) (AnonFile, bool) {
	return AnonFile{}, false
}

// File returns one file by identifier.
func (g *OtmpfileLinkGuard) File(id string) (AnonFile, bool) {
	return AnonFile{}, false
}

// Files returns every live file ordered by identifier.
func (g *OtmpfileLinkGuard) Files() []AnonFile {
	return nil
}

// DirEntries returns the visible names of one directory ordered by name.
func (g *OtmpfileLinkGuard) DirEntries(dir string) []string {
	return nil
}

// Stats reports the current guard counters.
func (g *OtmpfileLinkGuard) Stats() OtmpStats {
	return OtmpStats{}
}

// Snapshot exports directories, files and the entry table.
func (g *OtmpfileLinkGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *OtmpfileLinkGuard) Restore(data []byte) error {
	return errNotImplemented
}

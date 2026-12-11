package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"sync"
)

// Errors reported by the link quota table.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrEntryExists     = errors.New("directory entry already exists")
	ErrEntryNotFound   = errors.New("directory entry not found")
	ErrInodeNotFound   = errors.New("inode not found")
	ErrInodeReclaimed  = errors.New("inode already reclaimed")
	ErrLinkQuota       = errors.New("link quota exhausted")
	ErrLinkCap         = errors.New("inode link capacity exhausted")
	ErrInodeCap        = errors.New("inode capacity exhausted")
	ErrEntryCap        = errors.New("directory entry capacity exhausted")
	ErrNameTooLong     = errors.New("directory entry name too long")
	ErrStaleGeneration = errors.New("inode generation is quarantined")
	ErrHandleClosed    = errors.New("inode handle already closed")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Inode states kept by the quota table.
const (
	InodeLinked      = "linked"
	InodeQuarantined = "quarantined"
	InodeReclaimed   = "reclaimed"
)

// Directory entry states kept by the quota table.
const (
	EntryBound    = "bound"
	EntryReleased = "released"
)

// Handle states kept by the quota table.
const (
	HandleOpen   = "open"
	HandleClosed = "closed"
)

// Quarantine states kept for orphan inodes.
const (
	QuarantineParked    = "parked"
	QuarantineCollected = "collected"
)

// QuotaConfig bounds one link quota table.
type QuotaConfig struct {
	MaxInodes    int
	MaxEntries   int
	MaxLinks     int
	MaxNameBytes int
}

// Inode is the externally visible state of one inode.
type Inode struct {
	InodeID    string
	Links      int
	State      string
	Generation uint64
	Size       int64
}

// DirEntry is one name bound to an inode.
type DirEntry struct {
	Parent     string
	Name       string
	InodeID    string
	Generation uint64
	State      string
}

// InodeHandle is one open handle to an inode generation.
type InodeHandle struct {
	HandleID   string
	InodeID    string
	Generation uint64
	State      string
}

// QuotaStats counts the activity of one link quota table.
type QuotaStats struct {
	Inodes      int
	Linked      int
	Quarantined int
	Reclaimed   int
	Entries     int
	Handles     int
	OpenHandles int
	QuotaUsed   int
	QuotaFree   int
	Rejected    int
	TotalLinks  int
}

// InodeQuotaTable owns directory entries, inode link counts, the shared link
// quota and the quarantine queue for orphan inodes.
type InodeQuotaTable struct {
	cfg         QuotaConfig
	mu          sync.RWMutex
	seq         uint64
	inodes      map[string]*inodeRecord
	entries     map[entryKey]DirEntry
	handles     map[string]*InodeHandle
	quarantine  map[string]uint64
	linked      int
	reclaimed   int
	handleCount int
	open        int
	rejected    int
}

// inodeRecord is one inode and the state that is not part of its public view.
type inodeRecord struct {
	inode Inode
	open  int
}

type entryKey struct {
	parent string
	name   string
}

const snapshotMagic = "ILQ1"

type snapshotPayload struct {
	Version      int                  `json:"version"`
	Config       QuotaConfig          `json:"config"`
	Sequence     uint64               `json:"sequence"`
	Inodes       []Inode              `json:"inodes"`
	Entries      []DirEntry           `json:"entries"`
	Handles      []InodeHandle        `json:"handles"`
	Quarantine   []snapshotQuarantine `json:"quarantine"`
	Rejected     int                  `json:"rejected"`
	Reclaimed    int                  `json:"reclaimed"`
	HandlesTotal int                  `json:"handles_total"`
}

type snapshotQuarantine struct {
	InodeID    string `json:"inode_id"`
	Generation uint64 `json:"generation"`
}

// NewInodeQuotaTable builds an empty table with the given bounds.
func NewInodeQuotaTable(cfg QuotaConfig) *InodeQuotaTable {
	return &InodeQuotaTable{
		cfg:        cfg,
		seq:        1,
		inodes:     make(map[string]*inodeRecord),
		entries:    make(map[entryKey]DirEntry),
		handles:    make(map[string]*InodeHandle),
		quarantine: make(map[string]uint64),
	}
}

// Configure replaces the bounds of the table.
func (t *InodeQuotaTable) Configure(cfg QuotaConfig) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !validQuotaConfig(cfg) || t.linked+len(t.quarantine) > cfg.MaxInodes ||
		len(t.entries) > cfg.MaxEntries {
		t.rejected++
		return ErrInvalidArgument
	}
	for _, entry := range t.entries {
		if len(entry.Name) > cfg.MaxNameBytes {
			t.rejected++
			return ErrInvalidArgument
		}
	}
	for _, record := range t.inodes {
		if record.inode.State == InodeLinked && record.inode.Links > cfg.MaxLinks {
			t.rejected++
			return ErrInvalidArgument
		}
	}
	t.cfg = cfg
	t.seq++
	return nil
}

// Config returns the bounds the table was built with.
func (t *InodeQuotaTable) Config() QuotaConfig {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cfg
}

// Sequence reports the next logical sequence number.
func (t *InodeQuotaTable) Sequence() uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.seq
}

// Acquire reserves one link quota slot and binds a new inode to a directory
// entry.
func (t *InodeQuotaTable) Acquire(parent, name string, size int64) (DirEntry, Inode, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.validatePathLocked(parent, name); err != nil {
		return DirEntry{}, Inode{}, t.rejectLocked(err)
	}
	key := entryKey{parent: parent, name: name}
	if _, ok := t.entries[key]; ok {
		return DirEntry{}, Inode{}, t.rejectLocked(ErrEntryExists)
	}
	if t.linked+len(t.quarantine) >= t.cfg.MaxInodes {
		return DirEntry{}, Inode{}, t.rejectLocked(ErrInodeCap)
	}
	if len(t.entries) >= t.cfg.MaxEntries {
		return DirEntry{}, Inode{}, t.rejectLocked(ErrEntryCap)
	}

	generation := t.seq
	inodeID := makeSequencedID('i', generation)
	t.seq++
	inode := Inode{
		InodeID:    inodeID,
		Links:      1,
		State:      InodeLinked,
		Generation: generation,
		Size:       size,
	}
	entry := DirEntry{
		Parent:     parent,
		Name:       name,
		InodeID:    inodeID,
		Generation: generation,
		State:      EntryBound,
	}
	t.inodes[inodeID] = &inodeRecord{inode: inode}
	t.entries[key] = entry
	t.linked++
	return entry, inode, nil
}

// Attach binds one more directory entry to an inode and charges one link quota
// slot.
func (t *InodeQuotaTable) Attach(inodeID, parent, name string) (DirEntry, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if inodeID == "" {
		return DirEntry{}, t.rejectLocked(ErrInvalidArgument)
	}
	if err := t.validatePathLocked(parent, name); err != nil {
		return DirEntry{}, t.rejectLocked(err)
	}
	record, ok := t.inodes[inodeID]
	if !ok {
		if t.retiredInodeIDLocked(inodeID) {
			return DirEntry{}, t.rejectLocked(ErrInodeReclaimed)
		}
		return DirEntry{}, t.rejectLocked(ErrInodeNotFound)
	}
	switch record.inode.State {
	case InodeQuarantined:
		return DirEntry{}, t.rejectLocked(ErrStaleGeneration)
	case InodeReclaimed:
		return DirEntry{}, t.rejectLocked(ErrInodeReclaimed)
	case InodeLinked:
	default:
		return DirEntry{}, t.rejectLocked(ErrInodeNotFound)
	}
	key := entryKey{parent: parent, name: name}
	if _, ok := t.entries[key]; ok {
		return DirEntry{}, t.rejectLocked(ErrEntryExists)
	}
	if len(t.entries) >= t.cfg.MaxEntries {
		return DirEntry{}, t.rejectLocked(ErrLinkQuota)
	}
	if record.inode.Links >= t.cfg.MaxLinks {
		return DirEntry{}, t.rejectLocked(ErrLinkCap)
	}

	t.seq++
	record.inode.Links++
	entry := DirEntry{
		Parent:     parent,
		Name:       name,
		InodeID:    inodeID,
		Generation: record.inode.Generation,
		State:      EntryBound,
	}
	t.entries[key] = entry
	return entry, nil
}

// Detach releases one directory entry, drops the inode link count and parks a
// link-free inode in the quarantine queue.
func (t *InodeQuotaTable) Detach(parent, name string) (DirEntry, Inode, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.validatePathLocked(parent, name); err != nil {
		return DirEntry{}, Inode{}, t.rejectLocked(err)
	}
	key := entryKey{parent: parent, name: name}
	entry, ok := t.entries[key]
	if !ok {
		return DirEntry{}, Inode{}, t.rejectLocked(ErrEntryNotFound)
	}
	record, ok := t.inodes[entry.InodeID]
	if !ok {
		return DirEntry{}, Inode{}, t.rejectLocked(ErrInodeNotFound)
	}
	if record.inode.Links <= 0 {
		return DirEntry{}, Inode{}, t.rejectLocked(ErrInodeNotFound)
	}

	delete(t.entries, key)
	record.inode.Links--
	if record.inode.Links == 0 {
		record.inode.State = InodeQuarantined
		t.quarantine[record.inode.InodeID] = record.inode.Generation
		t.linked--
	}
	t.seq++
	entry.State = EntryReleased
	return entry, record.inode, nil
}

// Rename moves one directory entry to another parent and name without changing
// its link count or quota charge.
func (t *InodeQuotaTable) Rename(parent, name, newParent, newName string) (DirEntry, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.validatePathLocked(parent, name); err != nil {
		return DirEntry{}, t.rejectLocked(err)
	}
	if err := t.validatePathLocked(newParent, newName); err != nil {
		return DirEntry{}, t.rejectLocked(err)
	}
	oldKey := entryKey{parent: parent, name: name}
	entry, ok := t.entries[oldKey]
	if !ok {
		return DirEntry{}, t.rejectLocked(ErrEntryNotFound)
	}
	newKey := entryKey{parent: newParent, name: newName}
	if oldKey != newKey {
		if _, ok := t.entries[newKey]; ok {
			return DirEntry{}, t.rejectLocked(ErrEntryExists)
		}
		delete(t.entries, oldKey)
		entry.Parent = newParent
		entry.Name = newName
		t.entries[newKey] = entry
	}
	t.seq++
	return entry, nil
}

// Open opens a handle to one inode generation.
func (t *InodeQuotaTable) Open(inodeID string) (InodeHandle, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if inodeID == "" {
		return InodeHandle{}, t.rejectLocked(ErrInvalidArgument)
	}
	record, ok := t.inodes[inodeID]
	if !ok {
		if t.retiredInodeIDLocked(inodeID) {
			return InodeHandle{}, t.rejectLocked(ErrInodeReclaimed)
		}
		return InodeHandle{}, t.rejectLocked(ErrInodeNotFound)
	}
	switch record.inode.State {
	case InodeLinked, InodeQuarantined:
	case InodeReclaimed:
		return InodeHandle{}, t.rejectLocked(ErrInodeReclaimed)
	default:
		return InodeHandle{}, t.rejectLocked(ErrInodeNotFound)
	}
	handle := InodeHandle{
		HandleID:   makeSequencedID('h', t.seq),
		InodeID:    inodeID,
		Generation: record.inode.Generation,
		State:      HandleOpen,
	}
	t.seq++
	t.handles[handle.HandleID] = &handle
	t.handleCount++
	record.open++
	t.open++
	return handle, nil
}

// Read reads the inode behind an open handle.
func (t *InodeQuotaTable) Read(handleID string) (Inode, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	handle, ok := t.handles[handleID]
	if !ok || handle.State != HandleOpen {
		return Inode{}, ErrHandleClosed
	}
	record, ok := t.inodes[handle.InodeID]
	if !ok {
		return Inode{}, ErrInodeNotFound
	}
	if record.inode.State == InodeReclaimed {
		return Inode{}, ErrInodeReclaimed
	}
	if record.inode.Generation != handle.Generation {
		return Inode{}, ErrStaleGeneration
	}
	return record.inode, nil
}

// Close closes one inode handle.
func (t *InodeQuotaTable) Close(handleID string) (InodeHandle, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	handle, ok := t.handles[handleID]
	if !ok || handle.State != HandleOpen {
		return InodeHandle{}, t.rejectLocked(ErrHandleClosed)
	}
	record, ok := t.inodes[handle.InodeID]
	if !ok {
		return InodeHandle{}, t.rejectLocked(ErrInodeNotFound)
	}
	handle.State = HandleClosed
	delete(t.handles, handleID)
	if record.open > 0 {
		record.open--
	}
	if t.open > 0 {
		t.open--
	}
	t.seq++
	return *handle, nil
}

// EntryOf returns one directory entry.
func (t *InodeQuotaTable) EntryOf(parent, name string) (DirEntry, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	entry, ok := t.entries[entryKey{parent: parent, name: name}]
	return entry, ok
}

// InodeOf returns the public view of one inode.
func (t *InodeQuotaTable) InodeOf(inodeID string) (Inode, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	record, ok := t.inodes[inodeID]
	if !ok {
		if sequence, valid := parseSequencedID('i', inodeID); valid && sequence < t.seq {
			return Inode{InodeID: inodeID, State: InodeReclaimed, Generation: sequence}, true
		}
		return Inode{}, false
	}
	return record.inode, true
}

// EntriesOf lists every bound entry under one parent.
func (t *InodeQuotaTable) EntriesOf(parent string) []DirEntry {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var entries []DirEntry
	for key, entry := range t.entries {
		if key.parent == parent {
			entries = append(entries, entry)
		}
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Name == entries[j].Name {
			return entries[i].InodeID < entries[j].InodeID
		}
		return entries[i].Name < entries[j].Name
	})
	return entries
}

// InodeCount reports how many inodes the table tracks.
func (t *InodeQuotaTable) InodeCount() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.linked + len(t.quarantine)
}

// EntryCount reports how many bound directory entries the table tracks.
func (t *InodeQuotaTable) EntryCount() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.entries)
}

// LinkCountOf reports the link count of one inode.
func (t *InodeQuotaTable) LinkCountOf(inodeID string) int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	record, ok := t.inodes[inodeID]
	if !ok {
		return 0
	}
	return record.inode.Links
}

// OpenHandleCount reports how many open handles exist.
func (t *InodeQuotaTable) OpenHandleCount() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.open
}

// QuotaUsed reports how many link quota slots are charged.
func (t *InodeQuotaTable) QuotaUsed() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.entries)
}

// QuotaFree reports how many link quota slots remain.
func (t *InodeQuotaTable) QuotaFree() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cfg.MaxEntries - len(t.entries)
}

// QuarantineCount reports how many orphan inodes wait in quarantine.
func (t *InodeQuotaTable) QuarantineCount() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.quarantine)
}

// Reclaim frees quarantined inodes that have no open handle and reports how
// many were reclaimed.
func (t *InodeQuotaTable) Reclaim() (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	reclaimed := 0
	for inodeID, generation := range t.quarantine {
		record, ok := t.inodes[inodeID]
		if !ok || record.inode.State != InodeQuarantined ||
			record.inode.Generation != generation || record.open != 0 {
			continue
		}
		delete(t.inodes, inodeID)
		delete(t.quarantine, inodeID)
		t.reclaimed++
		reclaimed++
	}
	if reclaimed > 0 {
		t.seq++
	}
	return reclaimed, nil
}

// Stats reports the counters of the table.
func (t *InodeQuotaTable) Stats() QuotaStats {
	t.mu.RLock()
	defer t.mu.RUnlock()
	used := len(t.entries)
	return QuotaStats{
		Inodes:      t.linked + len(t.quarantine),
		Linked:      t.linked,
		Quarantined: len(t.quarantine),
		Reclaimed:   t.reclaimed,
		Entries:     used,
		Handles:     t.handleCount,
		OpenHandles: t.open,
		QuotaUsed:   used,
		QuotaFree:   t.cfg.MaxEntries - used,
		Rejected:    t.rejected,
		TotalLinks:  used,
	}
}

// Snapshot exports entries, inodes, handles, the quarantine queue and counters.
func (t *InodeQuotaTable) Snapshot() ([]byte, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	payload := snapshotPayload{
		Version:      1,
		Config:       t.cfg,
		Sequence:     t.seq,
		Inodes:       make([]Inode, 0, len(t.inodes)),
		Entries:      make([]DirEntry, 0, len(t.entries)),
		Handles:      make([]InodeHandle, 0, len(t.handles)),
		Quarantine:   make([]snapshotQuarantine, 0, len(t.quarantine)),
		Rejected:     t.rejected,
		Reclaimed:    t.reclaimed,
		HandlesTotal: t.handleCount,
	}
	for _, record := range t.inodes {
		payload.Inodes = append(payload.Inodes, record.inode)
	}
	for _, entry := range t.entries {
		payload.Entries = append(payload.Entries, entry)
	}
	for _, handle := range t.handles {
		payload.Handles = append(payload.Handles, *handle)
	}
	for inodeID, generation := range t.quarantine {
		payload.Quarantine = append(payload.Quarantine, snapshotQuarantine{
			InodeID:    inodeID,
			Generation: generation,
		})
	}
	sort.Slice(payload.Inodes, func(i, j int) bool {
		return payload.Inodes[i].InodeID < payload.Inodes[j].InodeID
	})
	sort.Slice(payload.Entries, func(i, j int) bool {
		if payload.Entries[i].Parent == payload.Entries[j].Parent {
			return payload.Entries[i].Name < payload.Entries[j].Name
		}
		return payload.Entries[i].Parent < payload.Entries[j].Parent
	})
	sort.Slice(payload.Handles, func(i, j int) bool {
		return payload.Handles[i].HandleID < payload.Handles[j].HandleID
	})
	sort.Slice(payload.Quarantine, func(i, j int) bool {
		return payload.Quarantine[i].InodeID < payload.Quarantine[j].InodeID
	})
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	data := make([]byte, 0, len(snapshotMagic)+sha256.Size+len(body))
	data = append(data, snapshotMagic...)
	data = append(data, sum[:]...)
	data = append(data, body...)
	return data, nil
}

// Restore replaces the whole table state with a snapshot.
func (t *InodeQuotaTable) Restore(data []byte) error {
	if len(data) <= len(snapshotMagic)+sha256.Size || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return ErrBadSnapshot
	}
	sumStart := len(snapshotMagic)
	sumEnd := sumStart + sha256.Size
	body := data[sumEnd:]
	sum := sha256.Sum256(body)
	if !bytes.Equal(sum[:], data[sumStart:sumEnd]) {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(body, &payload); err != nil || payload.Version != 1 ||
		!validQuotaConfig(payload.Config) || payload.Sequence == 0 || payload.Rejected < 0 ||
		payload.Reclaimed < 0 || payload.HandlesTotal < 0 {
		return ErrBadSnapshot
	}

	next := &InodeQuotaTable{
		cfg:         payload.Config,
		seq:         payload.Sequence,
		inodes:      make(map[string]*inodeRecord, len(payload.Inodes)),
		entries:     make(map[entryKey]DirEntry, len(payload.Entries)),
		handles:     make(map[string]*InodeHandle, len(payload.Handles)),
		quarantine:  make(map[string]uint64, len(payload.Quarantine)),
		rejected:    payload.Rejected,
		reclaimed:   payload.Reclaimed,
		handleCount: payload.HandlesTotal,
	}
	linksByInode := make(map[string]int, len(payload.Inodes))
	generations := make(map[uint64]string, len(payload.Inodes))
	for _, inode := range payload.Inodes {
		if inode.InodeID == "" || inode.Generation == 0 || inode.Links < 0 {
			return ErrBadSnapshot
		}
		sequence, valid := parseSequencedID('i', inode.InodeID)
		if !valid || sequence != inode.Generation || sequence >= payload.Sequence {
			return ErrBadSnapshot
		}
		if _, exists := generations[inode.Generation]; exists {
			return ErrBadSnapshot
		}
		if _, exists := next.inodes[inode.InodeID]; exists {
			return ErrBadSnapshot
		}
		switch inode.State {
		case InodeLinked:
			if inode.Links == 0 || inode.Links > payload.Config.MaxLinks {
				return ErrBadSnapshot
			}
			next.linked++
		case InodeQuarantined:
			if inode.Links != 0 {
				return ErrBadSnapshot
			}
		case InodeReclaimed:
			return ErrBadSnapshot
		default:
			return ErrBadSnapshot
		}
		generations[inode.Generation] = inode.InodeID
		next.inodes[inode.InodeID] = &inodeRecord{inode: inode}
	}
	if len(payload.Entries) > payload.Config.MaxEntries {
		return ErrBadSnapshot
	}
	for _, entry := range payload.Entries {
		if entry.State != EntryBound || entry.Parent == "" || entry.Name == "" ||
			len(entry.Name) > payload.Config.MaxNameBytes || entry.InodeID == "" || entry.Generation == 0 {
			return ErrBadSnapshot
		}
		key := entryKey{parent: entry.Parent, name: entry.Name}
		if _, exists := next.entries[key]; exists {
			return ErrBadSnapshot
		}
		record, exists := next.inodes[entry.InodeID]
		if !exists || record.inode.State != InodeLinked || record.inode.Generation != entry.Generation {
			return ErrBadSnapshot
		}
		linksByInode[entry.InodeID]++
		if linksByInode[entry.InodeID] > record.inode.Links {
			return ErrBadSnapshot
		}
		next.entries[key] = entry
	}
	for inodeID, record := range next.inodes {
		if record.inode.State == InodeLinked {
			if linksByInode[inodeID] != record.inode.Links {
				return ErrBadSnapshot
			}
		} else if linksByInode[inodeID] != 0 {
			return ErrBadSnapshot
		}
	}
	for _, handle := range payload.Handles {
		if handle.HandleID == "" || handle.InodeID == "" || handle.Generation == 0 {
			return ErrBadSnapshot
		}
		sequence, valid := parseSequencedID('h', handle.HandleID)
		if !valid || sequence >= payload.Sequence {
			return ErrBadSnapshot
		}
		if _, exists := next.handles[handle.HandleID]; exists {
			return ErrBadSnapshot
		}
		record, exists := next.inodes[handle.InodeID]
		if !exists || record.inode.Generation != handle.Generation {
			return ErrBadSnapshot
		}
		switch handle.State {
		case HandleOpen:
			if record.inode.State == InodeReclaimed {
				return ErrBadSnapshot
			}
			record.open++
			next.open++
		case HandleClosed:
			return ErrBadSnapshot
		default:
			return ErrBadSnapshot
		}
		handleCopy := handle
		next.handles[handle.HandleID] = &handleCopy
	}
	for _, item := range payload.Quarantine {
		if item.InodeID == "" || item.Generation == 0 {
			return ErrBadSnapshot
		}
		if _, exists := next.quarantine[item.InodeID]; exists {
			return ErrBadSnapshot
		}
		record, exists := next.inodes[item.InodeID]
		if !exists || record.inode.State != InodeQuarantined ||
			record.inode.Generation != item.Generation {
			return ErrBadSnapshot
		}
		next.quarantine[item.InodeID] = item.Generation
	}
	quarantinedInodes := 0
	for _, record := range next.inodes {
		if record.inode.State == InodeQuarantined {
			quarantinedInodes++
		}
	}
	if len(next.quarantine) != quarantinedInodes || next.linked+quarantinedInodes > payload.Config.MaxInodes ||
		next.handleCount < next.open || next.handleCount < len(payload.Handles) {
		return ErrBadSnapshot
	}

	t.mu.Lock()
	t.cfg = next.cfg
	t.seq = next.seq
	t.inodes = next.inodes
	t.entries = next.entries
	t.handles = next.handles
	t.quarantine = next.quarantine
	t.linked = next.linked
	t.reclaimed = next.reclaimed
	t.handleCount = next.handleCount
	t.open = next.open
	t.rejected = next.rejected
	t.mu.Unlock()
	return nil
}

func makeSequencedID(prefix byte, sequence uint64) string {
	buf := make([]byte, 0, 21)
	buf = append(buf, prefix)
	buf = strconv.AppendUint(buf, sequence, 10)
	return string(buf)
}

func parseSequencedID(prefix byte, id string) (uint64, bool) {
	if len(id) < 2 || id[0] != prefix {
		return 0, false
	}
	sequence, err := strconv.ParseUint(id[1:], 10, 64)
	if err != nil || sequence == 0 || makeSequencedID(prefix, sequence) != id {
		return 0, false
	}
	return sequence, true
}

func (t *InodeQuotaTable) retiredInodeIDLocked(inodeID string) bool {
	sequence, ok := parseSequencedID('i', inodeID)
	return ok && sequence < t.seq
}

func (t *InodeQuotaTable) validatePathLocked(parent, name string) error {
	if parent == "" || name == "" {
		return ErrInvalidArgument
	}
	if len(name) > t.cfg.MaxNameBytes {
		return ErrNameTooLong
	}
	return nil
}

func (t *InodeQuotaTable) rejectLocked(err error) error {
	t.rejected++
	return err
}

// validQuotaConfig reports whether the bounds are usable.
func validQuotaConfig(cfg QuotaConfig) bool {
	return cfg.MaxInodes > 0 && cfg.MaxEntries > 0 &&
		cfg.MaxLinks > 0 && cfg.MaxNameBytes > 0
}

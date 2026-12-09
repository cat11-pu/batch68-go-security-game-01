package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

var (
	ErrInvalidFile          = errors.New("invalid file request")
	ErrFileExists           = errors.New("file already exists")
	ErrFileNotFound         = errors.New("file not found")
	ErrInvalidBlockSize     = errors.New("invalid block size")
	ErrInvalidSize          = errors.New("invalid file size")
	ErrFileSizeBudget       = errors.New("file size budget exceeded")
	ErrUnsupportedAlgorithm = errors.New("unsupported hash algorithm")
	ErrInvalidState         = errors.New("operation invalid in the current seal state")
	ErrWritableMapping      = errors.New("file still has writable mappings")
	ErrMappingBudget        = errors.New("writable mapping budget exceeded")
	ErrBadMapping           = errors.New("writable mapping not found")
	ErrReadOnly             = errors.New("sealed file is read only")
	ErrPageRange            = errors.New("page index out of range")
	ErrPageTooLarge         = errors.New("page data exceeds the block size")
	ErrTreeBudget           = errors.New("merkle tree block budget exceeded")
	ErrNotPersisted         = errors.New("merkle tree is not persisted")
	ErrAlreadySealed        = errors.New("file is already sealed")
	ErrNotSealed            = errors.New("file is not sealed")
	ErrIntegrity            = errors.New("page integrity check failed")
	ErrVersionMismatch      = errors.New("descriptor version mismatch")
	ErrRootMismatch         = errors.New("descriptor root mismatch")
	ErrDescriptorMismatch   = errors.New("descriptor does not match the file")
	ErrBadSnapshot          = errors.New("malformed integrity snapshot")
)

const (
	sealSnapshotMagic   = "gsb/batch68-go-safety-sys-04/fsverity-page-seal"
	sealSnapshotVersion = 1
	leafDigestDomain    = "fsverity-page-seal/leaf/v1"
	treeBlockDomain     = "fsverity-page-seal/tree-block/v1"
	supportedAlgorithm  = "sha256"
	defaultMaxFileBytes = int64(1 << 20)
	defaultMaxBlocks    = 64
	defaultBlockSize    = 4096
	defaultMaps         = 4
)

type SealState string

const (
	StateUnsealed      SealState = "unsealed"
	StateBuilding      SealState = "building"
	StateTreePersisted SealState = "tree_persisted"
	StateSealed        SealState = "sealed"
)

type PageRecord struct {
	Index int
	Data  []byte
	Hash  string
}

type FileRecord struct {
	Inode            string
	Version          uint64
	State            SealState
	BlockSize        int
	Size             int64
	Algorithm        string
	Root             string
	TreeBlocks       int
	WritableMappings int
	Sealed           bool
	Pages            []PageRecord
}

type SealDescriptor struct {
	Inode      string
	Version    uint64
	Algorithm  string
	BlockSize  int
	Root       string
	TreeBlocks int
	Pages      int
}

type SealConfig struct {
	MaxFileBytes    int64
	MaxTreeBlocks   int
	MaxBlockSize    int
	MaxWritableMaps int
}

type SealStats struct {
	Files           int
	Sealed          int
	Pages           int
	Verified        int
	IntegrityErrors int
	Rejected        int
	Aborted         int
	Restored        int
}

type treeBlock struct {
	Level  int      `json:"level"`
	Hashes []string `json:"hashes"`
}

type merkleTree struct {
	LeafHashes []string    `json:"leaf_hashes"`
	Blocks     []treeBlock `json:"blocks"`
	Root       string      `json:"root"`
}

type sealFile struct {
	record     FileRecord
	mappings   map[int]struct{}
	tree       *merkleTree
	descriptor *SealDescriptor
	cache      map[int][]byte
}

type snapshotFile struct {
	Record     FileRecord      `json:"record"`
	Mappings   []int           `json:"mappings"`
	Tree       *merkleTree     `json:"tree,omitempty"`
	Descriptor *SealDescriptor `json:"descriptor,omitempty"`
	Cache      map[int][]byte  `json:"cache,omitempty"`
}

type snapshotData struct {
	Magic     string         `json:"magic"`
	Version   int            `json:"version"`
	Config    SealConfig     `json:"config"`
	NextToken int            `json:"next_token"`
	Stats     SealStats      `json:"stats"`
	Files     []snapshotFile `json:"files"`
}

type FsverityPageSeal struct {
	cfg       SealConfig
	mu        sync.Mutex
	files     map[string]*sealFile
	nextToken int
	stats     SealStats
}

func NewFsverityPageSeal(cfg SealConfig) *FsverityPageSeal {
	return &FsverityPageSeal{
		cfg:       normalizeConfig(cfg),
		files:     make(map[string]*sealFile),
		nextToken: 0,
	}
}

func (s *FsverityPageSeal) Config() SealConfig { return s.cfg }

func normalizeConfig(cfg SealConfig) SealConfig {
	if cfg.MaxFileBytes <= 0 {
		cfg.MaxFileBytes = defaultMaxFileBytes
	}
	if cfg.MaxTreeBlocks <= 0 {
		cfg.MaxTreeBlocks = defaultMaxBlocks
	}
	if cfg.MaxBlockSize <= 0 {
		cfg.MaxBlockSize = defaultBlockSize
	}
	if cfg.MaxWritableMaps <= 0 {
		cfg.MaxWritableMaps = defaultMaps
	}
	return cfg
}

func cloneBytes(input []byte) []byte {
	if input == nil {
		return nil
	}
	output := make([]byte, len(input))
	copy(output, input)
	return output
}

func pageCount(size int64, blockSize int) int {
	if size <= 0 {
		return 0
	}
	return int((size-1)/int64(blockSize) + 1)
}

func validBlockSize(blockSize, maxBlockSize int) bool {
	return blockSize > 0 && blockSize <= maxBlockSize && blockSize&(blockSize-1) == 0
}

func writeDigestFrame(hasher interface{ Write([]byte) (int, error) }, value []byte) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(value)))
	_, _ = hasher.Write(length[:])
	_, _ = hasher.Write(value)
}

func digestFrames(domain string, frames ...[]byte) string {
	hasher := sha256.New()
	writeDigestFrame(hasher, []byte(domain))
	for _, frame := range frames {
		writeDigestFrame(hasher, frame)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func leafDigest(page int, data []byte) string {
	var index [8]byte
	binary.BigEndian.PutUint64(index[:], uint64(page))
	return digestFrames(leafDigestDomain, index[:], data)
}

func treeBlockDigest(level int, hashes []string) string {
	var levelBytes [8]byte
	var countBytes [8]byte
	binary.BigEndian.PutUint64(levelBytes[:], uint64(level))
	binary.BigEndian.PutUint64(countBytes[:], uint64(len(hashes)))
	frames := make([][]byte, 0, len(hashes)+2)
	frames = append(frames, levelBytes[:], countBytes[:])
	for _, hashValue := range hashes {
		frames = append(frames, []byte(hashValue))
	}
	return digestFrames(treeBlockDomain, frames...)
}

func treeHashCapacity(blockSize int) int {
	capacity := blockSize / sha256.Size
	if capacity < 2 {
		return 2
	}
	return capacity
}

func estimatedTreeBlocks(pages, blockSize int) int {
	capacity := treeHashCapacity(blockSize)
	count := 0
	current := pages
	for {
		blocks := (current + capacity - 1) / capacity
		count += blocks
		current = blocks
		if current == 1 {
			count++
			return count
		}
	}
}

func buildMerkleTree(pages []PageRecord, blockSize int) *merkleTree {
	tree := &merkleTree{
		LeafHashes: make([]string, len(pages)),
		Blocks:     make([]treeBlock, 0),
	}
	for index := range pages {
		tree.LeafHashes[index] = leafDigest(index, pages[index].Data)
	}

	current := tree.LeafHashes
	for level := 0; ; level++ {
		capacity := treeHashCapacity(blockSize)
		next := make([]string, 0)
		for start := 0; start < len(current); start += capacity {
			end := start + capacity
			if end > len(current) {
				end = len(current)
			}
			chunk := append([]string(nil), current[start:end]...)
			tree.Blocks = append(tree.Blocks, treeBlock{Level: level, Hashes: chunk})
			next = append(next, treeBlockDigest(level, chunk))
		}
		current = next
		if len(current) == 1 {
			rootBlock := treeBlock{Level: level + 1, Hashes: []string{current[0]}}
			tree.Blocks = append(tree.Blocks, rootBlock)
			tree.Root = treeBlockDigest(level+1, rootBlock.Hashes)
			return tree
		}
	}
}

func (s *FsverityPageSeal) recordLocked(file *sealFile) FileRecord {
	record := file.record
	record.WritableMappings = len(file.mappings)
	if file.descriptor != nil {
		record.Root = file.descriptor.Root
		record.TreeBlocks = file.descriptor.TreeBlocks
	} else if file.tree != nil {
		record.Root = file.tree.Root
		record.TreeBlocks = len(file.tree.Blocks)
	}
	return record
}

func (s *FsverityPageSeal) rejectLocked() { s.stats.Rejected++ }

func (s *FsverityPageSeal) CreateFile(inode string, size int64, blockSize int) (FileRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if inode == "" {
		s.rejectLocked()
		return FileRecord{}, ErrInvalidFile
	}
	if size <= 0 {
		s.rejectLocked()
		return FileRecord{}, ErrInvalidSize
	}
	if size > s.cfg.MaxFileBytes {
		s.rejectLocked()
		return FileRecord{}, ErrFileSizeBudget
	}
	if !validBlockSize(blockSize, s.cfg.MaxBlockSize) {
		s.rejectLocked()
		return FileRecord{}, ErrInvalidBlockSize
	}
	if _, exists := s.files[inode]; exists {
		s.rejectLocked()
		return FileRecord{}, ErrFileExists
	}

	pages := pageCount(size, blockSize)
	pageRecords := make([]PageRecord, pages)
	for index := range pageRecords {
		pageRecords[index] = PageRecord{Index: index}
	}
	file := &sealFile{
		record: FileRecord{
			Inode:     inode,
			Version:   1,
			State:     StateUnsealed,
			BlockSize: blockSize,
			Size:      size,
			Pages:     pageRecords,
		},
		mappings: make(map[int]struct{}),
		cache:    make(map[int][]byte),
	}
	s.files[inode] = file
	s.stats.Files++
	s.stats.Pages += pages
	return s.recordLocked(file), nil
}

func (s *FsverityPageSeal) WritePage(inode string, page int, data []byte) (FileRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return FileRecord{}, ErrFileNotFound
	}
	if file.record.State == StateSealed {
		s.rejectLocked()
		return FileRecord{}, ErrReadOnly
	}
	if file.record.State != StateUnsealed {
		s.rejectLocked()
		return FileRecord{}, ErrInvalidState
	}
	if page < 0 || page >= len(file.record.Pages) {
		s.rejectLocked()
		return FileRecord{}, ErrPageRange
	}
	if len(data) > file.record.BlockSize {
		s.rejectLocked()
		return FileRecord{}, ErrPageTooLarge
	}

	file.record.Pages[page].Data = cloneBytes(data)
	return s.recordLocked(file), nil
}

func (s *FsverityPageSeal) ReadPage(inode string, page int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return nil, ErrFileNotFound
	}
	if page < 0 || page >= len(file.record.Pages) {
		s.rejectLocked()
		return nil, ErrPageRange
	}

	if !file.record.Sealed || file.descriptor == nil || file.tree == nil {
		return cloneBytes(file.record.Pages[page].Data), nil
	}
	if file.tree.Root != file.descriptor.Root || file.record.Root != file.descriptor.Root {
		s.stats.IntegrityErrors++
		s.rejectLocked()
		return nil, fmt.Errorf("%w: descriptor root does not match persisted tree", ErrIntegrity)
	}

	if cached, ok := file.cache[page]; ok {
		return cloneBytes(cached), nil
	}

	pageRecord := file.record.Pages[page]
	computedLeaf := leafDigest(page, pageRecord.Data)
	if subtle.ConstantTimeCompare([]byte(computedLeaf), []byte(pageRecord.Hash)) != 1 {
		delete(file.cache, page)
		s.stats.IntegrityErrors++
		s.rejectLocked()
		return nil, fmt.Errorf("%w: inode=%q page=%d", ErrIntegrity, inode, page)
	}

	verifiedPage := cloneBytes(pageRecord.Data)
	file.cache[page] = verifiedPage
	s.stats.Verified++
	return cloneBytes(verifiedPage), nil
}

func (s *FsverityPageSeal) MapWritable(inode string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return 0, ErrFileNotFound
	}
	if file.record.State == StateSealed {
		s.rejectLocked()
		return 0, ErrReadOnly
	}
	if len(file.mappings) >= s.cfg.MaxWritableMaps {
		s.rejectLocked()
		return 0, ErrMappingBudget
	}

	s.nextToken++
	token := s.nextToken
	file.mappings[token] = struct{}{}
	file.record.WritableMappings = len(file.mappings)
	return token, nil
}

func (s *FsverityPageSeal) UnmapWritable(inode string, token int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return ErrFileNotFound
	}
	if token <= 0 {
		s.rejectLocked()
		return ErrBadMapping
	}
	if _, ok := file.mappings[token]; !ok {
		s.rejectLocked()
		return ErrBadMapping
	}

	delete(file.mappings, token)
	file.record.WritableMappings = len(file.mappings)
	return nil
}

func (s *FsverityPageSeal) BeginBuild(inode, algorithm string) (FileRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return FileRecord{}, ErrFileNotFound
	}
	if file.record.State == StateSealed {
		s.rejectLocked()
		return FileRecord{}, ErrAlreadySealed
	}
	if file.record.State != StateUnsealed {
		s.rejectLocked()
		return FileRecord{}, ErrInvalidState
	}
	if algorithm != supportedAlgorithm {
		s.rejectLocked()
		return FileRecord{}, ErrUnsupportedAlgorithm
	}

	requiredBlocks := estimatedTreeBlocks(len(file.record.Pages), file.record.BlockSize)
	if requiredBlocks > s.cfg.MaxTreeBlocks {
		s.rejectLocked()
		return FileRecord{}, ErrTreeBudget
	}

	tree := buildMerkleTree(file.record.Pages, file.record.BlockSize)
	if len(tree.Blocks) != requiredBlocks || len(tree.Blocks) > s.cfg.MaxTreeBlocks {
		s.rejectLocked()
		return FileRecord{}, ErrTreeBudget
	}

	for index := range file.record.Pages {
		file.record.Pages[index].Hash = tree.LeafHashes[index]
	}
	file.tree = tree
	file.descriptor = nil
	file.cache = make(map[int][]byte)
	file.record.Algorithm = supportedAlgorithm
	file.record.Root = tree.Root
	file.record.TreeBlocks = len(tree.Blocks)
	file.record.State = StateBuilding
	return s.recordLocked(file), nil
}

func (s *FsverityPageSeal) PersistTree(inode string) (FileRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return FileRecord{}, ErrFileNotFound
	}
	if file.record.State != StateBuilding || file.tree == nil {
		s.rejectLocked()
		return FileRecord{}, ErrInvalidState
	}

	file.record.State = StateTreePersisted
	file.record.Root = file.tree.Root
	file.record.TreeBlocks = len(file.tree.Blocks)
	return s.recordLocked(file), nil
}

func (s *FsverityPageSeal) CommitSeal(inode string) (SealDescriptor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return SealDescriptor{}, ErrFileNotFound
	}
	if file.record.State == StateSealed || file.record.Sealed {
		s.rejectLocked()
		return SealDescriptor{}, ErrAlreadySealed
	}
	if file.record.State == StateBuilding {
		s.rejectLocked()
		return SealDescriptor{}, ErrNotPersisted
	}
	if file.record.State != StateTreePersisted || file.tree == nil {
		s.rejectLocked()
		return SealDescriptor{}, ErrNotPersisted
	}
	if len(file.mappings) != 0 {
		s.rejectLocked()
		return SealDescriptor{}, ErrWritableMapping
	}

	rebuilt := buildMerkleTree(file.record.Pages, file.record.BlockSize)
	if rebuilt.Root != file.tree.Root || len(rebuilt.Blocks) != len(file.tree.Blocks) {
		s.stats.IntegrityErrors++
		s.rejectLocked()
		return SealDescriptor{}, fmt.Errorf("%w: pending tree does not match current pages", ErrIntegrity)
	}

	descriptor := SealDescriptor{
		Inode:      file.record.Inode,
		Version:    file.record.Version,
		Algorithm:  file.record.Algorithm,
		BlockSize:  file.record.BlockSize,
		Root:       file.tree.Root,
		TreeBlocks: len(file.tree.Blocks),
		Pages:      len(file.record.Pages),
	}
	file.descriptor = &descriptor
	file.record.Algorithm = descriptor.Algorithm
	file.record.Root = descriptor.Root
	file.record.TreeBlocks = descriptor.TreeBlocks
	file.record.Sealed = true
	file.record.State = StateSealed
	file.cache = make(map[int][]byte, len(file.record.Pages))
	for index := range file.record.Pages {
		file.cache[index] = cloneBytes(file.record.Pages[index].Data)
	}
	s.stats.Verified += len(file.record.Pages)
	s.stats.Sealed++
	return descriptor, nil
}

func (s *FsverityPageSeal) AbortBuild(inode string) (FileRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return FileRecord{}, ErrFileNotFound
	}
	if file.record.State != StateBuilding && file.record.State != StateTreePersisted {
		s.rejectLocked()
		return FileRecord{}, ErrInvalidState
	}

	file.tree = nil
	file.descriptor = nil
	file.cache = make(map[int][]byte)
	file.record.State = StateUnsealed
	file.record.Algorithm = ""
	file.record.Root = ""
	file.record.TreeBlocks = 0
	file.record.Sealed = false
	for index := range file.record.Pages {
		file.record.Pages[index].Hash = ""
	}
	s.stats.Aborted++
	return s.recordLocked(file), nil
}

func (s *FsverityPageSeal) WriteRawPage(inode string, page int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok {
		s.rejectLocked()
		return ErrFileNotFound
	}
	if page < 0 || page >= len(file.record.Pages) {
		s.rejectLocked()
		return ErrPageRange
	}
	if len(data) > file.record.BlockSize {
		s.rejectLocked()
		return ErrPageTooLarge
	}

	file.record.Pages[page].Data = cloneBytes(data)
	delete(file.cache, page)
	return nil
}

func (s *FsverityPageSeal) Descriptor(inode string) (SealDescriptor, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[inode]
	if !ok || file.descriptor == nil {
		return SealDescriptor{}, false
	}
	return *file.descriptor, true
}

func (s *FsverityPageSeal) VerifyDescriptor(desc SealDescriptor) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	file, ok := s.files[desc.Inode]
	if !ok {
		s.rejectLocked()
		return ErrDescriptorMismatch
	}
	if !file.record.Sealed || file.descriptor == nil {
		s.rejectLocked()
		return ErrNotSealed
	}

	stored := file.descriptor
	if desc.Version != stored.Version {
		s.rejectLocked()
		return ErrVersionMismatch
	}
	if desc.Root != stored.Root {
		s.rejectLocked()
		return ErrRootMismatch
	}
	if desc.Inode != stored.Inode || desc.Algorithm != stored.Algorithm ||
		desc.BlockSize != stored.BlockSize || desc.TreeBlocks != stored.TreeBlocks ||
		desc.Pages != stored.Pages {
		s.rejectLocked()
		return ErrDescriptorMismatch
	}
	if file.tree == nil || file.tree.Root != stored.Root || file.record.Root != stored.Root {
		s.rejectLocked()
		return ErrDescriptorMismatch
	}

	rebuilt := buildMerkleTree(file.record.Pages, file.record.BlockSize)
	if rebuilt.Root != stored.Root || len(rebuilt.Blocks) != stored.TreeBlocks {
		s.stats.IntegrityErrors++
		s.rejectLocked()
		return ErrRootMismatch
	}
	return nil
}

func (s *FsverityPageSeal) Stats() SealStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

func (s *FsverityPageSeal) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	inodes := make([]string, 0, len(s.files))
	for inode := range s.files {
		inodes = append(inodes, inode)
	}
	sort.Strings(inodes)

	snapshot := snapshotData{
		Magic:     sealSnapshotMagic,
		Version:   sealSnapshotVersion,
		Config:    s.cfg,
		NextToken: s.nextToken,
		Stats:     s.stats,
		Files:     make([]snapshotFile, 0, len(inodes)),
	}
	for _, inode := range inodes {
		file := s.files[inode]
		mappings := make([]int, 0, len(file.mappings))
		for token := range file.mappings {
			mappings = append(mappings, token)
		}
		sort.Ints(mappings)
		snapshot.Files = append(snapshot.Files, snapshotFile{
			Record:     file.record,
			Mappings:   mappings,
			Tree:       file.tree,
			Descriptor: file.descriptor,
			Cache:      file.cache,
		})
	}
	return json.Marshal(snapshot)
}

func (s *FsverityPageSeal) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	files := make(map[string]*sealFile, len(snapshot.Files))
	nextToken := snapshot.NextToken
	for _, item := range snapshot.Files {
		file := &sealFile{
			record:     item.Record,
			mappings:   make(map[int]struct{}, len(item.Mappings)),
			tree:       item.Tree,
			descriptor: item.Descriptor,
			cache:      item.Cache,
		}
		if file.cache == nil {
			file.cache = make(map[int][]byte)
		}
		for _, token := range item.Mappings {
			file.mappings[token] = struct{}{}
			if token > nextToken {
				nextToken = token
			}
		}
		file.record.WritableMappings = len(file.mappings)
		files[file.record.Inode] = file
	}

	s.files = files
	s.stats = snapshot.Stats
	s.nextToken = nextToken
	return nil
}

func validateSnapshot(snapshot *snapshotData) error {
	if snapshot.Magic != sealSnapshotMagic || snapshot.Version != sealSnapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot header", ErrBadSnapshot)
	}

	seenInodes := make(map[string]struct{}, len(snapshot.Files))
	for index := range snapshot.Files {
		item := &snapshot.Files[index]
		record := &item.Record
		if record.Inode == "" {
			return fmt.Errorf("%w: empty inode", ErrBadSnapshot)
		}
		if _, exists := seenInodes[record.Inode]; exists {
			return fmt.Errorf("%w: duplicate inode", ErrBadSnapshot)
		}
		seenInodes[record.Inode] = struct{}{}

		if record.Size <= 0 || !validBlockSize(record.BlockSize, record.BlockSize) {
			return fmt.Errorf("%w: invalid geometry for %q", ErrBadSnapshot, record.Inode)
		}
		if len(record.Pages) != pageCount(record.Size, record.BlockSize) {
			return fmt.Errorf("%w: page count for %q", ErrBadSnapshot, record.Inode)
		}
		for pageIndex, page := range record.Pages {
			if page.Index != pageIndex || len(page.Data) > record.BlockSize {
				return fmt.Errorf("%w: page geometry for %q", ErrBadSnapshot, record.Inode)
			}
		}

		switch record.State {
		case StateUnsealed, StateBuilding, StateTreePersisted, StateSealed:
		default:
			return fmt.Errorf("%w: unknown state for %q", ErrBadSnapshot, record.Inode)
		}
		if record.Sealed != (record.State == StateSealed) {
			return fmt.Errorf("%w: sealed flag mismatch for %q", ErrBadSnapshot, record.Inode)
		}

		tokens := make(map[int]struct{}, len(item.Mappings))
		for _, token := range item.Mappings {
			if token <= 0 {
				return fmt.Errorf("%w: invalid mapping token", ErrBadSnapshot)
			}
			if _, exists := tokens[token]; exists {
				return fmt.Errorf("%w: duplicate mapping token", ErrBadSnapshot)
			}
			tokens[token] = struct{}{}
		}
		if record.WritableMappings != len(item.Mappings) {
			return fmt.Errorf("%w: mapping count for %q", ErrBadSnapshot, record.Inode)
		}

		switch record.State {
		case StateUnsealed:
			if item.Tree != nil || item.Descriptor != nil || record.Root != "" ||
				record.TreeBlocks != 0 || len(item.Cache) != 0 {
				return fmt.Errorf("%w: unsealed metadata for %q", ErrBadSnapshot, record.Inode)
			}
			for _, page := range record.Pages {
				if page.Hash != "" {
					return fmt.Errorf("%w: unsealed leaf hash for %q", ErrBadSnapshot, record.Inode)
				}
			}
		case StateBuilding, StateTreePersisted:
			if item.Descriptor != nil {
				return fmt.Errorf("%w: descriptor published before commit for %q", ErrBadSnapshot, record.Inode)
			}
			if err := validateSnapshotTree(record, item.Tree); err != nil {
				return err
			}
			if record.TreeBlocks != len(item.Tree.Blocks) || record.Root != item.Tree.Root {
				return fmt.Errorf("%w: pending tree metadata for %q", ErrBadSnapshot, record.Inode)
			}
			if len(item.Cache) != 0 {
				return fmt.Errorf("%w: pending build cache for %q", ErrBadSnapshot, record.Inode)
			}
		case StateSealed:
			if item.Descriptor == nil {
				return fmt.Errorf("%w: missing sealed descriptor for %q", ErrBadSnapshot, record.Inode)
			}
			if err := validateSnapshotTree(record, item.Tree); err != nil {
				return err
			}
			descriptor := item.Descriptor
			if descriptor.Inode != record.Inode || descriptor.Version != record.Version ||
				descriptor.Algorithm != supportedAlgorithm || descriptor.BlockSize != record.BlockSize ||
				descriptor.Root != record.Root || descriptor.TreeBlocks != record.TreeBlocks ||
				descriptor.Pages != len(record.Pages) || descriptor.Root != item.Tree.Root ||
				descriptor.TreeBlocks != len(item.Tree.Blocks) {
				return fmt.Errorf("%w: descriptor/tree mismatch for %q", ErrBadSnapshot, record.Inode)
			}
			if err := validateSnapshotCache(record, item.Cache); err != nil {
				return err
			}
		}
	}

	if snapshot.Stats.Files != len(snapshot.Files) {
		return fmt.Errorf("%w: file statistics do not match snapshot", ErrBadSnapshot)
	}
	return nil
}

func validateSnapshotTree(record *FileRecord, tree *merkleTree) error {
	if tree == nil || len(tree.Blocks) == 0 || tree.Root == "" || len(tree.LeafHashes) != len(record.Pages) {
		return fmt.Errorf("%w: missing or incomplete merkle tree for %q", ErrBadSnapshot, record.Inode)
	}

	rebuilt := buildMerkleTree(record.Pages, record.BlockSize)
	if tree.Root != rebuilt.Root || len(tree.Blocks) != len(rebuilt.Blocks) ||
		len(tree.LeafHashes) != len(rebuilt.LeafHashes) {
		return fmt.Errorf("%w: merkle tree geometry or root mismatch for %q", ErrBadSnapshot, record.Inode)
	}

	for index := range record.Pages {
		if record.Pages[index].Hash != tree.LeafHashes[index] ||
			tree.LeafHashes[index] != rebuilt.LeafHashes[index] {
			return fmt.Errorf("%w: leaf hash mismatch for %q page=%d", ErrBadSnapshot, record.Inode, index)
		}
	}

	for levelIndex := range rebuilt.Blocks {
		wantBlock := rebuilt.Blocks[levelIndex]
		gotBlock := tree.Blocks[levelIndex]
		if gotBlock.Level != wantBlock.Level || len(gotBlock.Hashes) != len(wantBlock.Hashes) {
			return fmt.Errorf("%w: tree block geometry mismatch for %q block=%d", ErrBadSnapshot, record.Inode, levelIndex)
		}
		for hashIndex := range wantBlock.Hashes {
			if gotBlock.Hashes[hashIndex] != wantBlock.Hashes[hashIndex] {
				return fmt.Errorf("%w: tree block hash mismatch for %q block=%d hash=%d",
					ErrBadSnapshot, record.Inode, levelIndex, hashIndex)
			}
		}
	}
	return nil
}

func validateSnapshotCache(record *FileRecord, cache map[int][]byte) error {
	for page, cached := range cache {
		if page < 0 || page >= len(record.Pages) {
			return fmt.Errorf("%w: cache page out of range for %q page=%d", ErrBadSnapshot, record.Inode, page)
		}
		if len(cached) > record.BlockSize || !bytes.Equal(cached, record.Pages[page].Data) {
			return fmt.Errorf("%w: cache page does not match verified record for %q page=%d",
				ErrBadSnapshot, record.Inode, page)
		}
	}
	return nil
}

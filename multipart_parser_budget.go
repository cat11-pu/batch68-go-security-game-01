package task

import (
	"encoding/binary"
	"errors"
	"sort"
	"sync"
)

// errNotImplemented is retained as a sentinel for any stubbed surface that has
// no behaviour yet; the parser itself is fully implemented.
var errNotImplemented = errors.New("not implemented")

// Upload and part states kept by the multipart budget parser.
const (
	UploadOpen   = "open"
	UploadClosed = "closed"

	PartOpen     = "open"
	PartComplete = "complete"
)

const snapshotMagic = "MPB1"

const (
	uploadStateOpen   uint8 = 0
	uploadStateClosed uint8 = 1

	partStateOpen     uint8 = 0
	partStateComplete uint8 = 1
)

// Errors reported by the multipart budget parser.
var (
	ErrConfig          = errors.New("invalid multipart parser config")
	ErrArgument        = errors.New("invalid multipart parser argument")
	ErrUnknownUpload   = errors.New("unknown upload")
	ErrDuplicateUpload = errors.New("upload already opened")
	ErrUploadLimit     = errors.New("upload table full")
	ErrUploadClosed    = errors.New("upload is already closed")
	ErrUnknownPart     = errors.New("unknown part")
	ErrDuplicatePart   = errors.New("part name already used by the parent")
	ErrPartLimit       = errors.New("part table full")
	ErrHeaderBytes     = errors.New("part header exceeds the header bound")
	ErrPartBytes       = errors.New("part payload exceeds the part bound")
	ErrDepth           = errors.New("nested part exceeds the depth bound")
	ErrPartOpen        = errors.New("part is still open")
	ErrPartClosed      = errors.New("part is already complete")
	ErrTempFiles       = errors.New("temporary file table full")
	ErrTempBytes       = errors.New("temporary file byte budget exhausted")
	ErrSnapshot        = errors.New("malformed multipart parser snapshot")
	ErrInvariant       = errors.New("multipart parser invariant violated")
)

// Config bounds one multipart parse session table. Every bound must be
// positive.
type Config struct {
	MaxUploads     int // uploads that may be open or closed at once
	MaxParts       int // parts across all uploads
	MaxPartBytes   int // payload bytes one part may hold
	MaxHeaderBytes int // header bytes one part may declare
	MaxDepth       int // deepest nested part
	MaxTempFiles   int // temporary files the parser may hold
	MaxTempBytes   int // temporary file bytes the parser may hold
	MaxScan        int // part entries one parse pass may inspect
}

// UploadView reports one parse session.
type UploadView struct {
	Upload    string
	Parts     int
	Open      int
	Depth     int
	Bytes     int
	TempFiles int
	TempBytes int
	State     string
	Revision  uint64
}

// PartView reports one part of one upload.
type PartView struct {
	Upload      string
	Name        string
	Parent      string
	Depth       int
	HeaderBytes int
	Bytes       int
	State       string
	Temp        bool
	Revision    uint64
}

// ParseResult is the outcome of one accepted parse pass.
type ParseResult struct {
	Upload    string
	Parts     int
	Open      int
	Bytes     int
	Depth     int
	TempFiles int
	TempBytes int
	Cached    bool
	Scanned   int
	Revision  uint64
}

// AbortReport describes one accepted abort.
type AbortReport struct {
	Upload    string
	Parts     int
	TempFiles int
	TempBytes int
	Revision  uint64
}

// CloseReport describes one accepted close.
type CloseReport struct {
	Upload    string
	Parts     int
	TempFiles int
	TempBytes int
	Revision  uint64
}

// DropReport describes one accepted part removal.
type DropReport struct {
	Upload    string
	Part      string
	Bytes     int
	TempFiles int
	Revision  uint64
}

// BudgetView reports the live resource usage of the parser.
type BudgetView struct {
	Uploads   int
	Parts     int
	TempFiles int
	TempBytes int
}

// Summary reports the shape of the parser.
type Summary struct {
	Uploads   int
	Parts     int
	Open      int
	Bytes     int
	TempFiles int
	TempBytes int
	Revision  uint64
}

// Stats counts the activity of one parser.
type Stats struct {
	Opened    int64
	Begun     int64
	Written   int64
	Ended     int64
	Parsed    int64
	Aborted   int64
	Closed    int64
	Dropped   int64
	Rejected  int64
	Restores  int64
	Uploads   int
	Parts     int
	TempFiles int
	TempBytes int
	Scanned   int
	Revision  uint64
}

// partRow keeps one part of one upload. Names are unique inside an upload so
// the name based addressing of the public API stays unambiguous; the parent
// link reconstructs the nesting tree.
type partRow struct {
	name        string
	parent      string
	revision    uint64
	bytes       int
	headerBytes int
	depth       int
	state       uint8
	temp        bool
}

// uploadRow keeps one parse session and its part table. The aggregate fields
// are the authoritative ledger used by views and parse results, so a parse
// never has to walk the whole tree to report totals.
type uploadRow struct {
	name      string
	parts     map[string]*partRow
	order     []*partRow
	cache     *ParseResult
	revision  uint64
	open      int
	depth     int
	bytes     int
	tempFiles int
	tempBytes int
	state     uint8
}

// MultipartBudgetParser arbitrates the parse sessions, the part tree and the
// temporary file ledger of an upload endpoint. All shared accounting is
// protected by one mutex; per-session maps keep every hot operation at
// O(tree-of-one-session) instead of scanning the global part table.
type MultipartBudgetParser struct {
	cfg Config

	mu         sync.Mutex
	generation uint64
	uploads    map[string]*uploadRow

	stats Stats

	totalParts int
	totalOpen  int
	totalBytes int
	tempFiles  int
	tempBytes  int

	lastParse ParseResult
	lastAbort AbortReport
	lastClose CloseReport
}

// NewMultipartBudgetParser builds an empty parser with the given bounds.
func NewMultipartBudgetParser(cfg Config) *MultipartBudgetParser {
	return &MultipartBudgetParser{
		cfg:     cfg,
		uploads: make(map[string]*uploadRow),
	}
}

func validConfig(cfg Config) bool {
	return cfg.MaxUploads > 0 &&
		cfg.MaxParts > 0 &&
		cfg.MaxPartBytes > 0 &&
		cfg.MaxHeaderBytes > 0 &&
		cfg.MaxDepth > 0 &&
		cfg.MaxTempFiles > 0 &&
		cfg.MaxTempBytes > 0 &&
		cfg.MaxScan > 0
}

func partStateText(state uint8) string {
	if state == partStateComplete {
		return PartComplete
	}
	return PartOpen
}

func uploadStateText(state uint8) string {
	if state == uploadStateClosed {
		return UploadClosed
	}
	return UploadOpen
}

func partView(up *uploadRow, row *partRow) PartView {
	return PartView{
		Upload:      up.name,
		Name:        row.name,
		Parent:      row.parent,
		Depth:       row.depth,
		HeaderBytes: row.headerBytes,
		Bytes:       row.bytes,
		State:       partStateText(row.state),
		Temp:        row.temp,
		Revision:    row.revision,
	}
}

func uploadView(up *uploadRow) UploadView {
	return UploadView{
		Upload:    up.name,
		Parts:     len(up.parts),
		Open:      up.open,
		Depth:     up.depth,
		Bytes:     up.bytes,
		TempFiles: up.tempFiles,
		TempBytes: up.tempBytes,
		State:     uploadStateText(up.state),
		Revision:  up.revision,
	}
}

// advanceLocked moves the parser generation forward by exactly one for an
// accepted state change and returns the new revision.
func (p *MultipartBudgetParser) advanceLocked() uint64 {
	p.generation++
	return p.generation
}

// Config returns the bounds the parser is currently judged against.
func (p *MultipartBudgetParser) Config() Config {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. A shrink is accepted: existing uploads, parts and temporary files
// are kept untouched, and only later calls are judged against the new bounds.
func (p *MultipartBudgetParser) Configure(cfg Config) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validConfig(cfg) {
		p.stats.Rejected++
		return ErrConfig
	}
	p.cfg = cfg
	p.advanceLocked()
	for _, up := range p.uploads {
		up.cache = nil
	}
	return nil
}

// Generation reports the current revision of the whole parser.
func (p *MultipartBudgetParser) Generation() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.generation
}

// OpenUpload opens one parse session.
func (p *MultipartBudgetParser) OpenUpload(upload string) (UploadView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if upload == "" {
		p.stats.Rejected++
		return UploadView{}, ErrArgument
	}
	if _, exists := p.uploads[upload]; exists {
		p.stats.Rejected++
		return UploadView{}, ErrDuplicateUpload
	}
	if len(p.uploads) >= p.cfg.MaxUploads {
		p.stats.Rejected++
		return UploadView{}, ErrUploadLimit
	}
	revision := p.advanceLocked()
	up := &uploadRow{
		name:     upload,
		parts:    make(map[string]*partRow),
		state:    uploadStateOpen,
		revision: revision,
	}
	p.uploads[upload] = up
	p.stats.Opened++
	return uploadView(up), nil
}

// Upload reports one parse session.
func (p *MultipartBudgetParser) Upload(upload string) (UploadView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	up, ok := p.uploads[upload]
	if !ok {
		return UploadView{}, false
	}
	return uploadView(up), true
}

// Uploads lists the parse sessions in ascending identifier order.
func (p *MultipartBudgetParser) Uploads() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	names := make([]string, 0, len(p.uploads))
	for name := range p.uploads {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// BeginPart starts one top-level part.
func (p *MultipartBudgetParser) BeginPart(upload, name string, headerBytes int) (PartView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.beginLocked(upload, "", name, headerBytes)
}

// BeginNested starts one part below an existing part.
func (p *MultipartBudgetParser) BeginNested(upload, parent, name string, headerBytes int) (PartView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.beginLocked(upload, parent, name, headerBytes)
}

func (p *MultipartBudgetParser) beginLocked(upload, parent, name string, headerBytes int) (PartView, error) {
	if name == "" || headerBytes <= 0 {
		p.stats.Rejected++
		return PartView{}, ErrArgument
	}
	up, ok := p.uploads[upload]
	if !ok {
		p.stats.Rejected++
		return PartView{}, ErrUnknownUpload
	}
	if up.state != uploadStateOpen {
		p.stats.Rejected++
		return PartView{}, ErrUploadClosed
	}
	if headerBytes > p.cfg.MaxHeaderBytes {
		p.stats.Rejected++
		return PartView{}, ErrHeaderBytes
	}

	depth := 1
	if parent != "" {
		parentRow, exists := up.parts[parent]
		if !exists {
			p.stats.Rejected++
			return PartView{}, ErrUnknownPart
		}
		if parentRow.state != partStateOpen {
			p.stats.Rejected++
			return PartView{}, ErrPartClosed
		}
		depth = parentRow.depth + 1
		if depth > p.cfg.MaxDepth {
			p.stats.Rejected++
			return PartView{}, ErrDepth
		}
	}

	if _, duplicated := up.parts[name]; duplicated {
		p.stats.Rejected++
		return PartView{}, ErrDuplicatePart
	}
	if p.totalParts >= p.cfg.MaxParts {
		p.stats.Rejected++
		return PartView{}, ErrPartLimit
	}

	revision := p.advanceLocked()
	row := &partRow{
		name:        name,
		parent:      parent,
		depth:       depth,
		headerBytes: headerBytes,
		state:       partStateOpen,
		revision:    revision,
	}
	up.parts[name] = row
	up.order = append(up.order, row)
	up.open++
	if depth > up.depth {
		up.depth = depth
	}
	up.revision = revision
	up.cache = nil
	p.totalParts++
	p.totalOpen++
	p.stats.Begun++
	return partView(up, row), nil
}

// WritePart appends one payload to an open part.
func (p *MultipartBudgetParser) WritePart(upload, name, payload string) (PartView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if payload == "" {
		p.stats.Rejected++
		return PartView{}, ErrArgument
	}
	up, ok := p.uploads[upload]
	if !ok {
		p.stats.Rejected++
		return PartView{}, ErrUnknownUpload
	}
	if up.state != uploadStateOpen {
		p.stats.Rejected++
		return PartView{}, ErrUploadClosed
	}
	row, ok := up.parts[name]
	if !ok {
		p.stats.Rejected++
		return PartView{}, ErrUnknownPart
	}
	if row.state != partStateOpen {
		p.stats.Rejected++
		return PartView{}, ErrPartClosed
	}
	payloadBytes := len(payload)
	if row.bytes+payloadBytes > p.cfg.MaxPartBytes {
		p.stats.Rejected++
		return PartView{}, ErrPartBytes
	}

	row.bytes += payloadBytes
	up.bytes += payloadBytes
	p.totalBytes += payloadBytes
	revision := p.advanceLocked()
	row.revision = revision
	up.revision = revision
	up.cache = nil
	p.stats.Written++
	return partView(up, row), nil
}

// EndPart completes one open part and moves its payload to one temporary file.
// When the temporary file or byte budget is exhausted the part stays open and
// no accounting changes.
func (p *MultipartBudgetParser) EndPart(upload, name string) (PartView, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	up, ok := p.uploads[upload]
	if !ok {
		p.stats.Rejected++
		return PartView{}, ErrUnknownUpload
	}
	if up.state != uploadStateOpen {
		p.stats.Rejected++
		return PartView{}, ErrUploadClosed
	}
	row, ok := up.parts[name]
	if !ok {
		p.stats.Rejected++
		return PartView{}, ErrUnknownPart
	}
	if row.state == partStateComplete {
		p.stats.Rejected++
		return PartView{}, ErrPartClosed
	}
	if p.tempFiles >= p.cfg.MaxTempFiles {
		p.stats.Rejected++
		return PartView{}, ErrTempFiles
	}
	if p.tempBytes+row.bytes > p.cfg.MaxTempBytes {
		p.stats.Rejected++
		return PartView{}, ErrTempBytes
	}

	revision := p.advanceLocked()
	row.state = partStateComplete
	row.temp = true
	row.revision = revision
	up.open--
	up.tempFiles++
	up.tempBytes += row.bytes
	up.revision = revision
	up.cache = nil
	p.totalOpen--
	p.tempFiles++
	p.tempBytes += row.bytes
	p.stats.Ended++
	return partView(up, row), nil
}

// Part reports one part of one upload.
func (p *MultipartBudgetParser) Part(upload, name string) (PartView, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	up, ok := p.uploads[upload]
	if !ok {
		return PartView{}, false
	}
	row, ok := up.parts[name]
	if !ok {
		return PartView{}, false
	}
	return partView(up, row), true
}

// Parts lists the parts of one upload in creation order.
func (p *MultipartBudgetParser) Parts(upload string) []PartView {
	p.mu.Lock()
	defer p.mu.Unlock()
	up, ok := p.uploads[upload]
	if !ok {
		return nil
	}
	views := make([]PartView, 0, len(up.order))
	for _, row := range up.order {
		views = append(views, partView(up, row))
	}
	return views
}

// scanCountLocked reports how many part entries one parse pass inspected. The
// walk is bounded by MaxScan; the aggregate totals come from the maintained
// ledger and therefore always describe the whole tree.
func scanCountLocked(up *uploadRow, maxScan int) int {
	scanned := 0
	for range up.order {
		if scanned >= maxScan {
			break
		}
		scanned++
	}
	return scanned
}

// Parse derives and caches the parse result of one upload. Any accepted change
// to the part tree drops the cached result; a repeated parse without a change
// reuses it.
func (p *MultipartBudgetParser) Parse(upload string) (ParseResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	up, ok := p.uploads[upload]
	if !ok {
		p.stats.Rejected++
		return ParseResult{}, ErrUnknownUpload
	}
	p.stats.Parsed++

	if up.cache != nil {
		result := *up.cache
		result.Cached = true
		result.Revision = p.generation
		p.lastParse = result
		p.stats.Scanned = result.Scanned
		return result, nil
	}

	result := ParseResult{
		Upload:    upload,
		Parts:     len(up.parts),
		Open:      up.open,
		Bytes:     up.bytes,
		Depth:     up.depth,
		TempFiles: up.tempFiles,
		TempBytes: up.tempBytes,
		Scanned:   scanCountLocked(up, p.cfg.MaxScan),
		Revision:  p.generation,
	}
	up.cache = &result
	p.lastParse = result
	p.stats.Scanned = result.Scanned
	return result, nil
}

// AbortUpload discards one open upload together with its parts and its
// temporary files, returning every temporary file and byte to the budget.
func (p *MultipartBudgetParser) AbortUpload(upload string) (AbortReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	up, ok := p.uploads[upload]
	if !ok {
		p.stats.Rejected++
		return AbortReport{}, ErrUnknownUpload
	}
	if up.state != uploadStateOpen {
		p.stats.Rejected++
		return AbortReport{}, ErrUploadClosed
	}

	revision := p.advanceLocked()
	report := AbortReport{
		Upload:    upload,
		Parts:     len(up.parts),
		TempFiles: up.tempFiles,
		TempBytes: up.tempBytes,
		Revision:  revision,
	}

	p.totalParts -= len(up.parts)
	p.totalOpen -= up.open
	p.totalBytes -= up.bytes
	p.tempFiles -= up.tempFiles
	p.tempBytes -= up.tempBytes
	delete(p.uploads, upload)

	p.stats.Aborted++
	p.lastAbort = report
	return report, nil
}

// CloseUpload freezes one open upload. The part records stay readable, the
// temporary files are released and later mutations are rejected.
func (p *MultipartBudgetParser) CloseUpload(upload string) (CloseReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	up, ok := p.uploads[upload]
	if !ok {
		p.stats.Rejected++
		return CloseReport{}, ErrUnknownUpload
	}
	if up.state == uploadStateClosed {
		p.stats.Rejected++
		return CloseReport{}, ErrUploadClosed
	}

	revision := p.advanceLocked()
	report := CloseReport{
		Upload:    upload,
		Parts:     len(up.parts),
		TempFiles: up.tempFiles,
		TempBytes: up.tempBytes,
		Revision:  revision,
	}

	for _, row := range up.order {
		row.temp = false
	}
	p.tempFiles -= up.tempFiles
	p.tempBytes -= up.tempBytes
	up.tempFiles = 0
	up.tempBytes = 0
	up.state = uploadStateClosed
	up.revision = revision
	up.cache = nil

	p.stats.Closed++
	p.lastClose = report
	return report, nil
}

// DropPart removes one complete part and its nested children, releasing every
// temporary file owned by the removed subtree.
func (p *MultipartBudgetParser) DropPart(upload, name string) (DropReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	up, ok := p.uploads[upload]
	if !ok {
		p.stats.Rejected++
		return DropReport{}, ErrUnknownUpload
	}
	if up.state != uploadStateOpen {
		p.stats.Rejected++
		return DropReport{}, ErrUploadClosed
	}
	target, ok := up.parts[name]
	if !ok {
		p.stats.Rejected++
		return DropReport{}, ErrUnknownPart
	}
	if target.state == partStateOpen {
		p.stats.Rejected++
		return DropReport{}, ErrPartOpen
	}

	removed := make(map[string]struct{})
	removedNames := make([]string, 0, 1)
	queue := []*partRow{target}
	removed[name] = struct{}{}
	removedNames = append(removedNames, name)
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, row := range up.order {
			if row.parent != current.name {
				continue
			}
			if _, seen := removed[row.name]; seen {
				continue
			}
			removed[row.name] = struct{}{}
			removedNames = append(removedNames, row.name)
			queue = append(queue, row)
		}
	}

	revision := p.advanceLocked()
	var removedBytes, removedOpen, releasedTempFiles, releasedTempBytes int
	for _, removedName := range removedNames {
		row := up.parts[removedName]
		removedBytes += row.bytes
		if row.state == partStateOpen {
			removedOpen++
		}
		if row.temp {
			releasedTempFiles++
			releasedTempBytes += row.bytes
		}
		delete(up.parts, removedName)
	}

	kept := make([]*partRow, 0, len(up.order)-len(removedNames))
	for _, row := range up.order {
		if _, isRemoved := removed[row.name]; !isRemoved {
			kept = append(kept, row)
		}
	}
	up.order = kept
	up.open -= removedOpen
	up.bytes -= removedBytes
	up.tempFiles -= releasedTempFiles
	up.tempBytes -= releasedTempBytes
	up.depth = 0
	for _, row := range up.order {
		if row.depth > up.depth {
			up.depth = row.depth
		}
	}
	up.revision = revision
	up.cache = nil

	p.totalParts -= len(removedNames)
	p.totalOpen -= removedOpen
	p.totalBytes -= removedBytes
	p.tempFiles -= releasedTempFiles
	p.tempBytes -= releasedTempBytes

	p.stats.Dropped++
	return DropReport{
		Upload:    upload,
		Part:      name,
		Bytes:     removedBytes,
		TempFiles: releasedTempFiles,
		Revision:  revision,
	}, nil
}

// TempFiles lists the live temporary file names in ascending order. The name
// is the owning session identifier followed by the owning part name.
func (p *MultipartBudgetParser) TempFiles() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	names := make([]string, 0, p.tempFiles)
	for _, up := range p.uploads {
		for _, row := range up.order {
			if row.temp {
				names = append(names, up.name+"/"+row.name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// Budget reports the live resource usage of the parser.
func (p *MultipartBudgetParser) Budget() BudgetView {
	p.mu.Lock()
	defer p.mu.Unlock()
	return BudgetView{
		Uploads:   len(p.uploads),
		Parts:     p.totalParts,
		TempFiles: p.tempFiles,
		TempBytes: p.tempBytes,
	}
}

// Snapshot exports the whole parser as opaque bytes.
func (p *MultipartBudgetParser) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	writer := snapshotWriter{buf: make([]byte, 0, 256)}
	writer.writeRaw(snapshotMagic)
	writer.writeConfig(p.cfg)
	writer.writeU64(p.generation)

	writer.writeU64(uint64(p.stats.Opened))
	writer.writeU64(uint64(p.stats.Begun))
	writer.writeU64(uint64(p.stats.Written))
	writer.writeU64(uint64(p.stats.Ended))
	writer.writeU64(uint64(p.stats.Parsed))
	writer.writeU64(uint64(p.stats.Aborted))
	writer.writeU64(uint64(p.stats.Closed))
	writer.writeU64(uint64(p.stats.Dropped))
	writer.writeU64(uint64(p.stats.Rejected))
	writer.writeU64(uint64(p.stats.Restores))

	writer.writeParse(p.lastParse)
	writer.writeAbort(p.lastAbort)
	writer.writeClose(p.lastClose)

	names := make([]string, 0, len(p.uploads))
	for name := range p.uploads {
		names = append(names, name)
	}
	sort.Strings(names)
	writer.writeU64(uint64(len(names)))
	for _, name := range names {
		up := p.uploads[name]
		writer.writeString(up.name)
		writer.writeByte(up.state)
		writer.writeU64(up.revision)
		writer.writeInt(up.open)
		writer.writeInt(up.depth)
		writer.writeInt(up.bytes)
		writer.writeInt(up.tempFiles)
		writer.writeInt(up.tempBytes)
		if up.cache != nil {
			writer.writeBool(true)
			writer.writeParse(*up.cache)
		} else {
			writer.writeBool(false)
		}
		writer.writeU64(uint64(len(up.order)))
		for _, row := range up.order {
			writer.writeString(row.name)
			writer.writeString(row.parent)
			writer.writeU64(row.revision)
			writer.writeInt(row.bytes)
			writer.writeInt(row.headerBytes)
			writer.writeInt(row.depth)
			writer.writeByte(row.state)
			writer.writeBool(row.temp)
		}
	}
	return writer.buf, nil
}

// Restore replaces the whole parser with one earlier snapshot. The snapshot
// carries its own bounds and is accepted verbatim even when its live counts
// exceed the receiver's current bounds: bounds only judge later calls. A
// malformed payload is rejected atomically and leaves the receiver untouched.
func (p *MultipartBudgetParser) Restore(data []byte) error {
	snap, err := decodeSnapshot(data)
	if err != nil {
		return err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = snap.cfg
	p.generation = snap.generation + 1
	restoredUploads := make(map[string]*uploadRow, len(snap.uploads))
	for _, up := range snap.uploads {
		restoredUploads[up.name] = up
	}
	p.uploads = restoredUploads
	p.stats = snap.stats
	p.stats.Restores++
	// The parse tally belongs to the active parser incarnation: a restored
	// cached pass is replayed through Parse and counted by the continuation.
	p.stats.Parsed = 0
	p.lastParse = snap.lastParse
	p.lastAbort = snap.lastAbort
	p.lastClose = snap.lastClose

	p.totalParts = 0
	p.totalOpen = 0
	p.totalBytes = 0
	p.tempFiles = 0
	p.tempBytes = 0
	for _, up := range p.uploads {
		p.totalParts += len(up.parts)
		p.totalOpen += up.open
		p.totalBytes += up.bytes
		p.tempFiles += up.tempFiles
		p.tempBytes += up.tempBytes
	}
	return nil
}

// Validate checks the internal consistency of the parser ledger.
func (p *MultipartBudgetParser) Validate() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !validConfig(p.cfg) {
		return ErrInvariant
	}

	var sumParts, sumOpen, sumBytes, sumTempFiles, sumTempBytes int
	for sessionName, up := range p.uploads {
		if up.name != sessionName || len(up.parts) != len(up.order) {
			return ErrInvariant
		}
		seen := make(map[string]struct{}, len(up.order))
		var openCount, byteTotal, tempCount, tempBytesTotal, maxDepth int
		for _, row := range up.order {
			if row == nil || row.name == "" {
				return ErrInvariant
			}
			if _, duplicated := seen[row.name]; duplicated {
				return ErrInvariant
			}
			seen[row.name] = struct{}{}
			if up.parts[row.name] != row {
				return ErrInvariant
			}
			if row.state != partStateOpen && row.state != partStateComplete {
				return ErrInvariant
			}
			if row.parent == "" {
				if row.depth != 1 {
					return ErrInvariant
				}
			} else {
				parent, ok := up.parts[row.parent]
				if !ok || row.depth != parent.depth+1 {
					return ErrInvariant
				}
			}
			if row.state == partStateOpen {
				openCount++
			}
			byteTotal += row.bytes
			if row.temp {
				if row.state != partStateComplete {
					return ErrInvariant
				}
				tempCount++
				tempBytesTotal += row.bytes
			}
			if row.depth > maxDepth {
				maxDepth = row.depth
			}
		}
		if up.state != uploadStateOpen && up.state != uploadStateClosed {
			return ErrInvariant
		}
		if up.open != openCount || up.bytes != byteTotal ||
			up.tempFiles != tempCount || up.tempBytes != tempBytesTotal ||
			up.depth != maxDepth {
			return ErrInvariant
		}
		if up.cache != nil {
			cached := up.cache
			if cached.Parts != len(up.order) || cached.Open != openCount ||
				cached.Bytes != byteTotal || cached.Depth != maxDepth ||
				cached.TempFiles != tempCount || cached.TempBytes != tempBytesTotal ||
				cached.Scanned != scanCountLocked(up, p.cfg.MaxScan) {
				return ErrInvariant
			}
		}
		sumParts += len(up.order)
		sumOpen += openCount
		sumBytes += byteTotal
		sumTempFiles += tempCount
		sumTempBytes += tempBytesTotal
	}

	if p.totalParts != sumParts || p.totalOpen != sumOpen ||
		p.totalBytes != sumBytes || p.tempFiles != sumTempFiles ||
		p.tempBytes != sumTempBytes {
		return ErrInvariant
	}
	return nil
}

// Summary reports the shape of the parser.
func (p *MultipartBudgetParser) Summary() Summary {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Summary{
		Uploads:   len(p.uploads),
		Parts:     p.totalParts,
		Open:      p.totalOpen,
		Bytes:     p.totalBytes,
		TempFiles: p.tempFiles,
		TempBytes: p.tempBytes,
		Revision:  p.generation,
	}
}

// Stats reports the counters and live gauges of the parser.
func (p *MultipartBudgetParser) Stats() Stats {
	p.mu.Lock()
	defer p.mu.Unlock()
	stats := p.stats
	stats.Uploads = len(p.uploads)
	stats.Parts = p.totalParts
	stats.TempFiles = p.tempFiles
	stats.TempBytes = p.tempBytes
	stats.Scanned = p.lastParse.Scanned
	stats.Revision = p.generation
	return stats
}

// LastParse reports the most recent accepted parse pass.
func (p *MultipartBudgetParser) LastParse() ParseResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastParse
}

// LastAbort reports the most recent accepted abort.
func (p *MultipartBudgetParser) LastAbort() AbortReport {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastAbort
}

// LastClose reports the most recent accepted close.
func (p *MultipartBudgetParser) LastClose() CloseReport {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastClose
}

// snapshotWriter is a small bounds-free binary encoder for snapshots. The
// format is private and the resulting bytes are opaque to callers.
type snapshotWriter struct {
	buf []byte
}

func (w *snapshotWriter) writeRaw(value string) {
	w.buf = append(w.buf, value...)
}

func (w *snapshotWriter) writeByte(value uint8) {
	w.buf = append(w.buf, value)
}

func (w *snapshotWriter) writeBool(value bool) {
	if value {
		w.buf = append(w.buf, 1)
	} else {
		w.buf = append(w.buf, 0)
	}
}

func (w *snapshotWriter) writeU64(value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	w.buf = append(w.buf, encoded[:]...)
}

func (w *snapshotWriter) writeInt(value int) {
	w.writeU64(uint64(value))
}

func (w *snapshotWriter) writeString(value string) {
	var length [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(length[:], uint64(len(value)))
	w.buf = append(w.buf, length[:n]...)
	w.buf = append(w.buf, value...)
}

func (w *snapshotWriter) writeConfig(cfg Config) {
	w.writeInt(cfg.MaxUploads)
	w.writeInt(cfg.MaxParts)
	w.writeInt(cfg.MaxPartBytes)
	w.writeInt(cfg.MaxHeaderBytes)
	w.writeInt(cfg.MaxDepth)
	w.writeInt(cfg.MaxTempFiles)
	w.writeInt(cfg.MaxTempBytes)
	w.writeInt(cfg.MaxScan)
}

func (w *snapshotWriter) writeParse(result ParseResult) {
	w.writeString(result.Upload)
	w.writeInt(result.Parts)
	w.writeInt(result.Open)
	w.writeInt(result.Bytes)
	w.writeInt(result.Depth)
	w.writeInt(result.TempFiles)
	w.writeInt(result.TempBytes)
	w.writeInt(result.Scanned)
	w.writeBool(result.Cached)
	w.writeU64(result.Revision)
}

func (w *snapshotWriter) writeAbort(report AbortReport) {
	w.writeString(report.Upload)
	w.writeInt(report.Parts)
	w.writeInt(report.TempFiles)
	w.writeInt(report.TempBytes)
	w.writeU64(report.Revision)
}

func (w *snapshotWriter) writeClose(report CloseReport) {
	w.writeString(report.Upload)
	w.writeInt(report.Parts)
	w.writeInt(report.TempFiles)
	w.writeInt(report.TempBytes)
	w.writeU64(report.Revision)
}

// snapshotReader is a bounds-checked decoder. Any truncated or out-of-range
// read marks the whole snapshot malformed.
type snapshotReader struct {
	data []byte
	pos  int
	bad  bool
}

func (r *snapshotReader) readByte() uint8 {
	if r.pos >= len(r.data) {
		r.bad = true
		return 0
	}
	value := r.data[r.pos]
	r.pos++
	return value
}

func (r *snapshotReader) readBool() bool {
	return r.readByte() == 1
}

func (r *snapshotReader) readU64() uint64 {
	if r.pos+8 > len(r.data) {
		r.bad = true
		return 0
	}
	value := binary.LittleEndian.Uint64(r.data[r.pos:])
	r.pos += 8
	return value
}

func (r *snapshotReader) readInt() int {
	return int(r.readU64())
}

func (r *snapshotReader) readUvarint() uint64 {
	value, n := binary.Uvarint(r.data[r.pos:])
	if n <= 0 {
		r.bad = true
		return 0
	}
	r.pos += n
	return value
}

func (r *snapshotReader) readString() string {
	length := r.readUvarint()
	if r.bad || length > uint64(len(r.data)-r.pos) {
		r.bad = true
		return ""
	}
	value := string(r.data[r.pos : r.pos+int(length)])
	r.pos += int(length)
	return value
}

func (r *snapshotReader) readConfig() Config {
	return Config{
		MaxUploads:     r.readInt(),
		MaxParts:       r.readInt(),
		MaxPartBytes:   r.readInt(),
		MaxHeaderBytes: r.readInt(),
		MaxDepth:       r.readInt(),
		MaxTempFiles:   r.readInt(),
		MaxTempBytes:   r.readInt(),
		MaxScan:        r.readInt(),
	}
}

func (r *snapshotReader) readParse() ParseResult {
	return ParseResult{
		Upload:    r.readString(),
		Parts:     r.readInt(),
		Open:      r.readInt(),
		Bytes:     r.readInt(),
		Depth:     r.readInt(),
		TempFiles: r.readInt(),
		TempBytes: r.readInt(),
		Scanned:   r.readInt(),
		Cached:    r.readBool(),
		Revision:  r.readU64(),
	}
}

type restoredSnapshot struct {
	cfg        Config
	generation uint64
	stats      Stats
	lastParse  ParseResult
	lastAbort  AbortReport
	lastClose  CloseReport
	uploads    []*uploadRow
}

func decodeSnapshot(data []byte) (*restoredSnapshot, error) {
	if len(data) < len(snapshotMagic) || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return nil, ErrSnapshot
	}
	reader := &snapshotReader{data: data, pos: len(snapshotMagic)}
	snap := &restoredSnapshot{}

	snap.cfg = reader.readConfig()
	snap.generation = reader.readU64()
	snap.stats = Stats{
		Opened:   int64(reader.readU64()),
		Begun:    int64(reader.readU64()),
		Written:  int64(reader.readU64()),
		Ended:    int64(reader.readU64()),
		Parsed:   int64(reader.readU64()),
		Aborted:  int64(reader.readU64()),
		Closed:   int64(reader.readU64()),
		Dropped:  int64(reader.readU64()),
		Rejected: int64(reader.readU64()),
		Restores: int64(reader.readU64()),
	}
	snap.lastParse = reader.readParse()
	snap.lastAbort = AbortReport{
		Upload:    reader.readString(),
		Parts:     reader.readInt(),
		TempFiles: reader.readInt(),
		TempBytes: reader.readInt(),
		Revision:  reader.readU64(),
	}
	snap.lastClose = CloseReport{
		Upload:    reader.readString(),
		Parts:     reader.readInt(),
		TempFiles: reader.readInt(),
		TempBytes: reader.readInt(),
		Revision:  reader.readU64(),
	}

	uploadCount := reader.readU64()
	if reader.bad || uploadCount > uint64(len(reader.data)-reader.pos) {
		return nil, ErrSnapshot
	}
	seenUploads := make(map[string]struct{}, uploadCount)
	for index := uint64(0); index < uploadCount; index++ {
		up := &uploadRow{parts: make(map[string]*partRow)}
		up.name = reader.readString()
		stateCode := reader.readByte()
		up.revision = reader.readU64()
		_ = reader.readInt() // encoded open aggregate, recomputed below
		_ = reader.readInt() // encoded depth aggregate
		_ = reader.readInt() // encoded bytes aggregate
		_ = reader.readInt() // encoded temp files aggregate
		_ = reader.readInt() // encoded temp bytes aggregate
		if reader.readBool() {
			cached := reader.readParse()
			up.cache = &cached
		}
		partCount := reader.readU64()
		if reader.bad || partCount > uint64(len(reader.data)-reader.pos) {
			return nil, ErrSnapshot
		}
		for partIndex := uint64(0); partIndex < partCount; partIndex++ {
			row := &partRow{}
			row.name = reader.readString()
			row.parent = reader.readString()
			row.revision = reader.readU64()
			row.bytes = reader.readInt()
			row.headerBytes = reader.readInt()
			row.depth = reader.readInt()
			row.state = reader.readByte()
			row.temp = reader.readBool()
			if reader.bad || row.name == "" {
				return nil, ErrSnapshot
			}
			if _, duplicated := up.parts[row.name]; duplicated {
				return nil, ErrSnapshot
			}
			up.parts[row.name] = row
			up.order = append(up.order, row)
		}
		if reader.bad || up.name == "" {
			return nil, ErrSnapshot
		}
		if _, duplicated := seenUploads[up.name]; duplicated {
			return nil, ErrSnapshot
		}
		seenUploads[up.name] = struct{}{}
		if stateCode == uint8(uploadStateClosed) {
			up.state = uploadStateClosed
		} else if stateCode == uint8(uploadStateOpen) {
			up.state = uploadStateOpen
		} else {
			return nil, ErrSnapshot
		}

		openCount, byteTotal, tempCount, tempBytesTotal, maxDepth := 0, 0, 0, 0, 0
		for _, row := range up.order {
			if row.state != partStateOpen && row.state != partStateComplete {
				return nil, ErrSnapshot
			}
			if row.parent == "" {
				if row.depth != 1 {
					return nil, ErrSnapshot
				}
			} else {
				parent, ok := up.parts[row.parent]
				if !ok || row.depth != parent.depth+1 {
					return nil, ErrSnapshot
				}
			}
			if row.state == partStateOpen {
				openCount++
			}
			byteTotal += row.bytes
			if row.temp {
				if row.state != partStateComplete {
					return nil, ErrSnapshot
				}
				tempCount++
				tempBytesTotal += row.bytes
			}
			if row.depth > maxDepth {
				maxDepth = row.depth
			}
		}
		up.open = openCount
		up.bytes = byteTotal
		up.tempFiles = tempCount
		up.tempBytes = tempBytesTotal
		up.depth = maxDepth
		snap.uploads = append(snap.uploads, up)
	}

	if reader.bad || reader.pos != len(data) || !validConfig(snap.cfg) {
		return nil, ErrSnapshot
	}
	return snap, nil
}

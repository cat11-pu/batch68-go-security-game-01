package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sort"
	"sync"
)

var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrObjectExists    = errors.New("object already registered")
	ErrObjectMissing   = errors.New("object is not registered")
	ErrObjectRetired   = errors.New("object is retired")
	ErrCardinalityCap  = errors.New("tag cardinality budget exhausted")
	ErrSegmentCap      = errors.New("posting segment budget exhausted")
	ErrTombstoneAbsent = errors.New("no live posting to revoke")
	ErrGenerationFence = errors.New("active segment must be sealed before merge")
	ErrBadExport       = errors.New("malformed posting export")
	ErrLedgerMismatch  = errors.New("posting ledger mismatch")
	ErrObjectCap       = fmt.Errorf("%w: object budget exhausted", ErrInvalidArgument)
	ErrPostingBytesCap = fmt.Errorf("%w: posting value exceeds byte budget", ErrInvalidArgument)
)

const (
	ObjectActive  = "active"
	ObjectRetired = "retired"

	SegmentOpen   = "open"
	SegmentSealed = "sealed"
	SegmentMerged = "merged"

	PostingLive       = "live"
	PostingTombstoned = "tombstoned"

	factLive      uint8 = 1
	factTombstone uint8 = 2

	objectStateActive  uint8 = 1
	objectStateRetired uint8 = 2

	invalidLink uint32 = ^uint32(0)

	exportMagic  = "gsb-tag-posting-plane-linked"
	exportFormat = 3
)

type PostingLimits struct {
	MaxObjects      int
	MaxCardsPerTag  int
	MaxSegments     int
	MaxPostingBytes int
}

type TrackedObject struct {
	ObjectID   string
	State      string
	Tags       int
	Generation uint64
}

type Posting struct {
	ObjectID   string
	Tag        string
	Value      string
	State      string
	Segment    uint64
	Generation uint64
}

type PostingSegment struct {
	SegmentID  uint64
	Generation uint64
	State      string
	Postings   int
	Tombstones int
}

type MergeReport struct {
	Segments   int
	Merged     int
	Dropped    int
	Generation uint64
}

type VacuumReport struct {
	Tombstones int
	Purged     int
}

type PostingStats struct {
	Objects    int
	Retired    int
	Postings   int
	Tombstones int
	Segments   int
	Open       int
	Sealed     int
	Merged     int
	Looks      int
	Rejected   int
	Generation uint64
}

type objectRecord struct {
	ID         string
	Tags       uint32
	Generation uint32
	Seq        uint32
	State      uint8
}

func (o objectRecord) view() TrackedObject {
	state := ObjectActive
	if o.State == objectStateRetired {
		state = ObjectRetired
	}
	return TrackedObject{ObjectID: o.ID, State: state, Tags: int(o.Tags), Generation: uint64(o.Generation)}
}

type objectTagKey struct {
	object uint32
	tag    uint32
}

type valuePairKey struct {
	tag   uint32
	value uint32
}

type fact struct {
	Version    uint64
	Segment    uint32
	Generation uint32
	Object     uint32
	Tag        uint32
	Value      uint32
	Kind       uint8
}

type currentEntry struct {
	Version    uint64
	Object     uint32
	Tag        uint32
	Value      uint32
	Segment    uint32
	Generation uint32
	Kind       uint8
	TagPrev    uint32
	TagNext    uint32
	ValuePrev  uint32
	ValueNext  uint32
}

type segmentState struct {
	ID         uint64
	Generation uint64
	State      string
	Facts      []fact
}

func (s *segmentState) view() PostingSegment {
	view := PostingSegment{SegmentID: s.ID, Generation: s.Generation, State: s.State, Postings: len(s.Facts)}
	for _, item := range s.Facts {
		if item.Kind == factTombstone {
			view.Tombstones++
		}
	}
	return view
}

type exportObject struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	Tags       int    `json:"tags"`
	Generation uint64 `json:"generation"`
	Seq        uint64 `json:"seq"`
}

type exportFact struct {
	Version    uint64 `json:"version"`
	Segment    uint64 `json:"segment"`
	Generation uint64 `json:"generation"`
	Object     uint32 `json:"object"`
	Tag        uint32 `json:"tag"`
	Value      uint32 `json:"value"`
	Kind       uint8  `json:"kind"`
}

type exportSegment struct {
	ID         uint64       `json:"id"`
	Generation uint64       `json:"generation"`
	State      string       `json:"state"`
	Facts      []exportFact `json:"facts"`
}

type exportCurrent struct {
	Object     uint32 `json:"object"`
	Tag        uint32 `json:"tag"`
	Value      uint32 `json:"value"`
	Kind       uint8  `json:"kind"`
	Version    uint64 `json:"version"`
	Segment    uint64 `json:"segment"`
	Generation uint64 `json:"generation"`
}

type exportEnvelope struct {
	Magic         string          `json:"magic"`
	Format        int             `json:"format"`
	Limits        PostingLimits   `json:"limits"`
	Epoch         uint64          `json:"epoch"`
	FactSeq       uint64          `json:"fact_seq"`
	SegmentSeq    uint64          `json:"segment_seq"`
	ActiveSegment uint64          `json:"active_segment"`
	Tombstones    int             `json:"tombstones"`
	Stats         PostingStats    `json:"stats"`
	Objects       []exportObject  `json:"objects"`
	Tags          []string        `json:"tags"`
	Values        []string        `json:"values"`
	Segments      []exportSegment `json:"segments"`
	Current       []exportCurrent `json:"current"`
}

type PostingPlane struct {
	limits PostingLimits
	mu     sync.Mutex

	epoch      uint64
	factSeq    uint64
	segmentSeq uint64
	activeID   uint64
	tombCount  int

	objects    []objectRecord
	objectByID map[string]uint32

	tags     []string
	tagByKey map[string]uint32
	cards    []uint32
	tagHead  []uint32

	values     []string
	valueByKey map[string]uint32
	valueHead  map[valuePairKey]uint32

	segments map[uint64]*segmentState

	entries []currentEntry
	current map[objectTagKey]uint32

	stats PostingStats
}

func NewPostingPlane(limits PostingLimits) *PostingPlane {
	return &PostingPlane{
		limits:     limits,
		epoch:      1,
		factSeq:    1,
		segmentSeq: 1,
		objectByID: make(map[string]uint32),
		tagByKey:   make(map[string]uint32),
		valueByKey: make(map[string]uint32),
		valueHead:  make(map[valuePairKey]uint32),
		segments:   make(map[uint64]*segmentState),
		current:    make(map[objectTagKey]uint32),
	}
}

func (p *PostingPlane) ApplyLimits(limits PostingLimits) error {
	if !validPostingLimits(limits) {
		return ErrInvalidArgument
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.limits = limits
	return nil
}

func (p *PostingPlane) Limits() PostingLimits {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.limits
}

func (p *PostingPlane) Epoch() uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.epoch
}

func (p *PostingPlane) RegisterObject(objectID string) (TrackedObject, error) {
	if objectID == "" {
		return TrackedObject{}, ErrInvalidArgument
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.objectByID[objectID]; exists {
		p.stats.Rejected++
		return TrackedObject{}, ErrObjectExists
	}
	if len(p.objects) >= p.limits.MaxObjects {
		p.stats.Rejected++
		return TrackedObject{}, ErrObjectCap
	}

	record := objectRecord{ID: objectID, State: objectStateActive, Generation: uint32(p.epoch), Seq: uint32(len(p.objects) + 1)}
	p.objectByID[objectID] = uint32(len(p.objects))
	p.objects = append(p.objects, record)
	return record.view(), nil
}

func (p *PostingPlane) RetireObject(objectID string) (TrackedObject, error) {
	if objectID == "" {
		return TrackedObject{}, ErrObjectMissing
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	objectIndex, ok := p.objectByID[objectID]
	if !ok {
		p.stats.Rejected++
		return TrackedObject{}, ErrObjectMissing
	}
	object := &p.objects[objectIndex]
	if object.State == objectStateRetired {
		p.stats.Rejected++
		return TrackedObject{}, ErrObjectRetired
	}

	for key, entryIndex := range p.current {
		if key.object != objectIndex {
			continue
		}
		entry := &p.entries[entryIndex]
		if entry.Kind != factLive {
			continue
		}
		p.unlinkTagLocked(entryIndex)
		p.unlinkValueLocked(entryIndex)
		if p.cards[key.tag] > 0 {
			p.cards[key.tag]--
		}
		if object.Tags > 0 {
			object.Tags--
		}
	}

	object.State = objectStateRetired
	object.Tags = 0
	return object.view(), nil
}

func (p *PostingPlane) Assign(objectID, tag, value string) (Posting, error) {
	if objectID == "" || tag == "" {
		return Posting{}, ErrInvalidArgument
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(value) > p.limits.MaxPostingBytes {
		p.stats.Rejected++
		return Posting{}, ErrPostingBytesCap
	}
	objectIndex, ok := p.objectByID[objectID]
	if !ok {
		p.stats.Rejected++
		return Posting{}, ErrObjectMissing
	}
	object := &p.objects[objectIndex]
	if object.State == objectStateRetired {
		p.stats.Rejected++
		return Posting{}, ErrObjectRetired
	}

	tagIndex, tagExists := p.tagByKey[tag]
	cardinality := uint32(0)
	if tagExists {
		cardinality = p.cards[tagIndex]
	} else {
		tagIndex = uint32(len(p.tags))
	}
	key := objectTagKey{object: objectIndex, tag: tagIndex}
	entryIndex, exists := p.current[key]

	wasTombstone := false
	oldValue := uint32(0)
	if exists {
		entry := &p.entries[entryIndex]
		wasTombstone = entry.Kind == factTombstone
		oldValue = entry.Value
	}
	newVisiblePair := !exists || wasTombstone
	if newVisiblePair && cardinality >= uint32(p.limits.MaxCardsPerTag) {
		p.stats.Rejected++
		return Posting{}, ErrCardinalityCap
	}

	if _, err := p.availableActiveSegmentLocked(); err != nil {
		p.stats.Rejected++
		return Posting{}, err
	}

	tagIndex = p.internTagLocked(tag)
	valueIndex := p.internValueLocked(value)
	key = objectTagKey{object: objectIndex, tag: tagIndex}
	segment, err := p.ensureActiveSegmentLocked()
	if err != nil {
		p.stats.Rejected++
		return Posting{}, err
	}

	version := p.factSeq
	p.factSeq++
	item := fact{
		Version: version, Segment: uint32(segment.ID), Generation: uint32(segment.Generation),
		Object: objectIndex, Tag: tagIndex, Value: valueIndex, Kind: factLive,
	}
	segment.Facts = append(segment.Facts, item)

	if !exists {
		entry := currentEntry{
			Version: version, Object: objectIndex, Tag: tagIndex, Value: valueIndex,
			Segment: uint32(segment.ID), Generation: uint32(segment.Generation), Kind: factLive,
			TagPrev: invalidLink, TagNext: invalidLink, ValuePrev: invalidLink, ValueNext: invalidLink,
		}
		p.entries = append(p.entries, entry)
		entryIndex = uint32(len(p.entries) - 1)
		p.current[key] = entryIndex
		p.linkTagAtHeadLocked(entryIndex)
		p.linkValueAtHeadLocked(entryIndex)
		p.cards[tagIndex]++
		object.Tags++
	} else {
		entry := &p.entries[entryIndex]
		entry.Version = version
		entry.Segment = uint32(segment.ID)
		entry.Generation = uint32(segment.Generation)
		entry.Kind = factLive
		if wasTombstone {
			entry.Value = valueIndex
			p.linkTagAtHeadLocked(entryIndex)
			p.linkValueAtHeadLocked(entryIndex)
			p.cards[tagIndex]++
			object.Tags++
			if p.tombCount > 0 {
				p.tombCount--
			}
		} else if oldValue != valueIndex {
			p.unlinkValueLocked(entryIndex)
			entry.Value = valueIndex
			p.linkValueAtHeadLocked(entryIndex)
		}
	}

	return p.postingViewLocked(item), nil
}

func (p *PostingPlane) Revoke(objectID, tag string) (TrackedObject, error) {
	if objectID == "" || tag == "" {
		return TrackedObject{}, ErrInvalidArgument
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	objectIndex, ok := p.objectByID[objectID]
	if !ok {
		p.stats.Rejected++
		return TrackedObject{}, ErrObjectMissing
	}
	object := &p.objects[objectIndex]
	if object.State == objectStateRetired {
		p.stats.Rejected++
		return TrackedObject{}, ErrObjectRetired
	}
	tagIndex, ok := p.tagByKey[tag]
	if !ok {
		p.stats.Rejected++
		return TrackedObject{}, ErrTombstoneAbsent
	}

	key := objectTagKey{object: objectIndex, tag: tagIndex}
	entryIndex, exists := p.current[key]
	if !exists {
		p.stats.Rejected++
		return TrackedObject{}, ErrTombstoneAbsent
	}
	entry := &p.entries[entryIndex]
	if entry.Kind != factLive {
		p.stats.Rejected++
		return TrackedObject{}, ErrTombstoneAbsent
	}

	segment, err := p.ensureActiveSegmentLocked()
	if err != nil {
		p.stats.Rejected++
		return TrackedObject{}, err
	}

	version := p.factSeq
	p.factSeq++
	item := fact{
		Version: version, Segment: uint32(segment.ID), Generation: uint32(segment.Generation),
		Object: objectIndex, Tag: tagIndex, Value: entry.Value, Kind: factTombstone,
	}
	segment.Facts = append(segment.Facts, item)

	entry.Version = version
	entry.Segment = uint32(segment.ID)
	entry.Generation = uint32(segment.Generation)
	entry.Kind = factTombstone
	p.unlinkTagLocked(entryIndex)
	p.unlinkValueLocked(entryIndex)
	p.tombCount++

	if p.cards[tagIndex] > 0 {
		p.cards[tagIndex]--
	}
	if object.Tags > 0 {
		object.Tags--
	}
	return object.view(), nil
}

func (p *PostingPlane) SealSegment() (PostingSegment, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.activeID == 0 {
		p.stats.Rejected++
		return PostingSegment{}, ErrInvalidArgument
	}
	segment := p.segments[p.activeID]
	if segment == nil || segment.State != SegmentOpen {
		p.activeID = 0
		p.stats.Rejected++
		return PostingSegment{}, ErrInvalidArgument
	}
	segment.State = SegmentSealed
	p.activeID = 0
	debug.FreeOSMemory()
	return segment.view(), nil
}

func (p *PostingPlane) MergeSegments() (MergeReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, segment := range p.segments {
		if segment.State == SegmentOpen {
			p.stats.Rejected++
			return MergeReport{}, ErrGenerationFence
		}
	}
	if p.activeID != 0 {
		p.stats.Rejected++
		return MergeReport{}, ErrGenerationFence
	}
	if len(p.segments) == 0 {
		return MergeReport{Generation: p.epoch}, nil
	}

	keys := make([]objectTagKey, 0, len(p.current))
	for key := range p.current {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].tag != keys[j].tag {
			return keys[i].tag < keys[j].tag
		}
		return keys[i].object < keys[j].object
	})

	inputFacts := 0
	sourceSegments := len(p.segments)
	for _, segment := range p.segments {
		inputFacts += len(segment.Facts)
	}

	newEpoch := p.epoch + 1
	newSegmentID := p.segmentSeq
	p.segmentSeq++
	merged := &segmentState{ID: newSegmentID, Generation: newEpoch, State: SegmentMerged}

	for _, key := range keys {
		entryIndex := p.current[key]
		entry := &p.entries[entryIndex]
		item := fact{
			Version:    p.factSeq,
			Segment:    uint32(newSegmentID),
			Generation: uint32(newEpoch),
			Object:     key.object,
			Tag:        key.tag,
			Value:      entry.Value,
			Kind:       entry.Kind,
		}
		p.factSeq++
		merged.Facts = append(merged.Facts, item)
		entry.Version = item.Version
		entry.Segment = uint32(newSegmentID)
		entry.Generation = uint32(newEpoch)
	}

	p.segments = make(map[uint64]*segmentState, 1)
	p.segments[newSegmentID] = merged
	p.activeID = 0
	p.epoch = newEpoch
	debug.FreeOSMemory()

	return MergeReport{Segments: 1, Merged: sourceSegments, Dropped: inputFacts - len(keys), Generation: newEpoch}, nil
}

func (p *PostingPlane) SegmentOf(segmentID uint64) (PostingSegment, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	segment, ok := p.segments[segmentID]
	if !ok {
		return PostingSegment{}, false
	}
	return segment.view(), true
}

func (p *PostingPlane) Vacuum() (VacuumReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	deadKeys := make([]objectTagKey, 0)
	deadSet := make(map[objectTagKey]struct{})
	for key, entryIndex := range p.current {
		if p.entries[entryIndex].Kind == factTombstone {
			deadKeys = append(deadKeys, key)
			deadSet[key] = struct{}{}
		}
	}
	for _, key := range deadKeys {
		delete(p.current, key)
		if p.tombCount > 0 {
			p.tombCount--
		}
	}

	keptVersions := make(map[uint64]struct{}, len(p.current))
	for _, entryIndex := range p.current {
		keptVersions[p.entries[entryIndex].Version] = struct{}{}
	}
	for segmentID, segment := range p.segments {
		filtered := segment.Facts[:0]
		for _, item := range segment.Facts {
			key := objectTagKey{object: item.Object, tag: item.Tag}
			if _, dead := deadSet[key]; dead {
				continue
			}
			if _, current := keptVersions[item.Version]; !current {
				continue
			}
			filtered = append(filtered, item)
		}
		segment.Facts = filtered
		if len(segment.Facts) == 0 {
			delete(p.segments, segmentID)
			if p.activeID == segmentID {
				p.activeID = 0
			}
		}
	}

	p.compactEntriesLocked()
	debug.FreeOSMemory()
	return VacuumReport{Tombstones: len(deadKeys), Purged: len(deadKeys)}, nil
}

func (p *PostingPlane) compactEntriesLocked() {
	newEntries := make([]currentEntry, 0, len(p.current))
	newCurrent := make(map[objectTagKey]uint32, len(p.current))
	for _, entry := range p.entries {
		key := objectTagKey{object: entry.Object, tag: entry.Tag}
		if _, alive := p.current[key]; !alive {
			continue
		}
		entry.TagPrev = invalidLink
		entry.TagNext = invalidLink
		entry.ValuePrev = invalidLink
		entry.ValueNext = invalidLink
		newIndex := uint32(len(newEntries))
		newEntries = append(newEntries, entry)
		newCurrent[key] = newIndex
	}
	p.entries = newEntries
	p.current = newCurrent
	p.tagHead = make([]uint32, len(p.tags))
	for i := range p.tagHead {
		p.tagHead[i] = invalidLink
	}
	p.valueHead = make(map[valuePairKey]uint32)
	for index := range p.entries {
		entry := &p.entries[index]
		if entry.Kind != factLive || p.objects[entry.Object].State != objectStateActive {
			continue
		}
		p.linkTagAtHeadLocked(uint32(index))
		p.linkValueAtHeadLocked(uint32(index))
	}
}

func (p *PostingPlane) Lookup(tag string) []TrackedObject {
	if tag == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.Looks++

	tagIndex, ok := p.tagByKey[tag]
	if !ok {
		return []TrackedObject{}
	}
	objectIndexes := make([]uint32, 0, int(p.cards[tagIndex]))
	for entryIndex := p.tagHead[tagIndex]; entryIndex != invalidLink; entryIndex = p.entries[entryIndex].TagNext {
		entry := &p.entries[entryIndex]
		object := p.objects[entry.Object]
		if entry.Kind == factLive && object.State == objectStateActive {
			objectIndexes = append(objectIndexes, entry.Object)
		}
	}
	return p.objectsBySequenceLocked(objectIndexes)
}

func (p *PostingPlane) LookupValue(tag, value string) []TrackedObject {
	if tag == "" {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stats.Looks++

	tagIndex, tagOK := p.tagByKey[tag]
	valueIndex, valueOK := p.valueByKey[value]
	if !tagOK || !valueOK {
		return []TrackedObject{}
	}
	pair := valuePairKey{tag: tagIndex, value: valueIndex}
	head, ok := p.valueHead[pair]
	if !ok {
		return []TrackedObject{}
	}
	objectIndexes := make([]uint32, 0)
	for entryIndex := head; entryIndex != invalidLink; entryIndex = p.entries[entryIndex].ValueNext {
		entry := &p.entries[entryIndex]
		object := p.objects[entry.Object]
		if entry.Kind == factLive && entry.Value == valueIndex && object.State == objectStateActive {
			objectIndexes = append(objectIndexes, entry.Object)
		}
	}
	return p.objectsBySequenceLocked(objectIndexes)
}

func (p *PostingPlane) objectsBySequenceLocked(objectIndexes []uint32) []TrackedObject {
	sort.Slice(objectIndexes, func(i, j int) bool {
		return p.objects[objectIndexes[i]].Seq < p.objects[objectIndexes[j]].Seq
	})
	result := make([]TrackedObject, 0, len(objectIndexes))
	for _, objectIndex := range objectIndexes {
		result = append(result, p.objects[objectIndex].view())
	}
	return result
}

func (p *PostingPlane) ValueOf(objectID, tag string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	objectIndex, ok := p.objectByID[objectID]
	if !ok || p.objects[objectIndex].State != objectStateActive {
		return "", false
	}
	tagIndex, ok := p.tagByKey[tag]
	if !ok {
		return "", false
	}
	entryIndex, ok := p.current[objectTagKey{object: objectIndex, tag: tagIndex}]
	if !ok || p.entries[entryIndex].Kind != factLive {
		return "", false
	}
	return p.values[p.entries[entryIndex].Value], true
}

func (p *PostingPlane) ObjectOf(objectID string) (TrackedObject, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	objectIndex, ok := p.objectByID[objectID]
	if !ok {
		return TrackedObject{}, false
	}
	return p.objects[objectIndex].view(), true
}

func (p *PostingPlane) PostingCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.current)
}

func (p *PostingPlane) TombstoneCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tombCount
}

func (p *PostingPlane) CardinalityOf(tag string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	tagIndex, ok := p.tagByKey[tag]
	if !ok {
		return 0
	}
	return int(p.cards[tagIndex])
}

func (p *PostingPlane) Stats() PostingStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snapshotStatsLocked()
}

func (p *PostingPlane) snapshotStatsLocked() PostingStats {
	stats := p.stats
	stats.Objects = len(p.objects)
	stats.Retired = 0
	for _, object := range p.objects {
		if object.State == objectStateRetired {
			stats.Retired++
		}
	}
	stats.Postings = len(p.current)
	stats.Tombstones = p.tombCount
	stats.Segments = len(p.segments)
	stats.Open, stats.Sealed, stats.Merged = 0, 0, 0
	for _, segment := range p.segments {
		switch segment.State {
		case SegmentOpen:
			stats.Open++
		case SegmentSealed:
			stats.Sealed++
		case SegmentMerged:
			stats.Merged++
		}
	}
	stats.Generation = p.epoch
	return stats
}

func (p *PostingPlane) ValidatePostings() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.tags) != len(p.cards) || len(p.tags) != len(p.tagHead) {
		return fmt.Errorf("%w: tag dictionaries are inconsistent", ErrLedgerMismatch)
	}
	for index, object := range p.objects {
		if p.objectByID[object.ID] != uint32(index) {
			return fmt.Errorf("%w: object dictionary inconsistent", ErrLedgerMismatch)
		}
	}
	for index, tag := range p.tags {
		if p.tagByKey[tag] != uint32(index) {
			return fmt.Errorf("%w: tag dictionary inconsistent", ErrLedgerMismatch)
		}
	}
	for index, value := range p.values {
		if p.valueByKey[value] != uint32(index) {
			return fmt.Errorf("%w: value dictionary inconsistent", ErrLedgerMismatch)
		}
	}

	versions := make(map[uint64]struct{})
	latest := make(map[objectTagKey]fact)
	openSegments := 0
	for segmentID, segment := range p.segments {
		if segment.ID != segmentID || segment.Generation == 0 {
			return fmt.Errorf("%w: segment metadata inconsistent", ErrLedgerMismatch)
		}
		switch segment.State {
		case SegmentOpen:
			openSegments++
		case SegmentSealed, SegmentMerged:
		default:
			return fmt.Errorf("%w: unknown segment state", ErrLedgerMismatch)
		}
		for _, item := range segment.Facts {
			if item.Version == 0 {
				return fmt.Errorf("%w: zero fact version", ErrLedgerMismatch)
			}
			if _, exists := versions[item.Version]; exists {
				return fmt.Errorf("%w: duplicate fact version", ErrLedgerMismatch)
			}
			versions[item.Version] = struct{}{}
			if int(item.Object) >= len(p.objects) || int(item.Tag) >= len(p.tags) || int(item.Value) >= len(p.values) {
				return fmt.Errorf("%w: fact dictionary reference out of range", ErrLedgerMismatch)
			}
			if uint64(item.Segment) != segmentID || uint64(item.Generation) != segment.Generation {
				return fmt.Errorf("%w: fact ownership mismatch", ErrLedgerMismatch)
			}
			key := objectTagKey{object: item.Object, tag: item.Tag}
			if previous, ok := latest[key]; !ok || item.Version > previous.Version {
				latest[key] = item
			}
		}
	}
	if p.activeID != 0 {
		active := p.segments[p.activeID]
		if active == nil || active.State != SegmentOpen || openSegments != 1 {
			return fmt.Errorf("%w: active fence inconsistent", ErrLedgerMismatch)
		}
	} else if openSegments != 0 {
		return fmt.Errorf("%w: open segment without active fence", ErrLedgerMismatch)
	}

	cardinality := make([]uint32, len(p.tags))
	objectTags := make(map[uint32]uint32)
	tombstones := 0
	expectedTagLinks := make(map[uint32]map[uint32]struct{})
	expectedValueLinks := make(map[valuePairKey]map[uint32]struct{})

	for key, entryIndex := range p.current {
		if int(key.object) >= len(p.objects) || int(key.tag) >= len(p.tags) || int(entryIndex) >= len(p.entries) {
			return fmt.Errorf("%w: current reference out of range", ErrLedgerMismatch)
		}
		entry := &p.entries[entryIndex]
		if entry.Object != key.object || entry.Tag != key.tag {
			return fmt.Errorf("%w: entry key mismatch", ErrLedgerMismatch)
		}
		latestFact, ok := latest[key]
		if !ok || latestFact.Version != entry.Version || latestFact.Kind != entry.Kind ||
			latestFact.Value != entry.Value || latestFact.Segment != entry.Segment ||
			latestFact.Generation != entry.Generation {
			return fmt.Errorf("%w: entry is not aligned with latest segment fact", ErrLedgerMismatch)
		}
		if entry.Kind == factTombstone {
			tombstones++
			continue
		}
		if entry.Kind != factLive || entry.Value >= uint32(len(p.values)) {
			return fmt.Errorf("%w: invalid live entry", ErrLedgerMismatch)
		}
		if p.objects[key.object].State != objectStateActive {
			continue
		}
		cardinality[key.tag]++
		objectTags[key.object]++
		if expectedTagLinks[key.tag] == nil {
			expectedTagLinks[key.tag] = make(map[uint32]struct{})
		}
		expectedTagLinks[key.tag][entryIndex] = struct{}{}
		pair := valuePairKey{tag: key.tag, value: entry.Value}
		if expectedValueLinks[pair] == nil {
			expectedValueLinks[pair] = make(map[uint32]struct{})
		}
		expectedValueLinks[pair][entryIndex] = struct{}{}
	}
	if tombstones != p.tombCount {
		return fmt.Errorf("%w: tombstone counter mismatch", ErrLedgerMismatch)
	}
	for tag, count := range cardinality {
		if p.cards[tag] != count {
			return fmt.Errorf("%w: cardinality mismatch tag %d", ErrLedgerMismatch, tag)
		}
	}
	for index, object := range p.objects {
		if object.State == objectStateRetired && object.Tags != 0 {
			return fmt.Errorf("%w: retired object has tags", ErrLedgerMismatch)
		}
		if object.State == objectStateActive && object.Tags != objectTags[uint32(index)] {
			return fmt.Errorf("%w: object tag count mismatch", ErrLedgerMismatch)
		}
	}

	for tagIndex := range p.tags {
		tag := uint32(tagIndex)
		wanted := expectedTagLinks[tag]
		seen, err := p.validateTagChainLocked(tag, wanted)
		if err != nil {
			return err
		}
		if len(seen) != len(wanted) {
			return fmt.Errorf("%w: tag chain length mismatch", ErrLedgerMismatch)
		}
	}
	for pair, wanted := range expectedValueLinks {
		seen, err := p.validateValueChainLocked(pair, wanted)
		if err != nil {
			return err
		}
		if len(seen) != len(wanted) {
			return fmt.Errorf("%w: value chain length mismatch", ErrLedgerMismatch)
		}
	}
	for pair := range p.valueHead {
		if _, ok := expectedValueLinks[pair]; !ok {
			return fmt.Errorf("%w: value index contains a stale pair", ErrLedgerMismatch)
		}
	}
	return nil
}

func (p *PostingPlane) validateTagChainLocked(tag uint32, wanted map[uint32]struct{}) (map[uint32]struct{}, error) {
	seen := make(map[uint32]struct{})
	previous := invalidLink
	for index := p.tagHead[tag]; index != invalidLink; index = p.entries[index].TagNext {
		if _, duplicate := seen[index]; duplicate {
			return nil, fmt.Errorf("%w: cyclic tag chain", ErrLedgerMismatch)
		}
		seen[index] = struct{}{}
		entry := &p.entries[index]
		if entry.Tag != tag || entry.TagPrev != previous {
			return nil, fmt.Errorf("%w: tag link broken", ErrLedgerMismatch)
		}
		previous = index
		if _, ok := wanted[index]; !ok {
			return nil, fmt.Errorf("%w: tag chain contains stale entry", ErrLedgerMismatch)
		}
	}
	return seen, nil
}

func (p *PostingPlane) validateValueChainLocked(pair valuePairKey, wanted map[uint32]struct{}) (map[uint32]struct{}, error) {
	head, ok := p.valueHead[pair]
	if !ok {
		return nil, fmt.Errorf("%w: missing value chain head", ErrLedgerMismatch)
	}
	seen := make(map[uint32]struct{})
	previous := invalidLink
	for index := head; index != invalidLink; index = p.entries[index].ValueNext {
		if _, duplicate := seen[index]; duplicate {
			return nil, fmt.Errorf("%w: cyclic value chain", ErrLedgerMismatch)
		}
		seen[index] = struct{}{}
		entry := &p.entries[index]
		if entry.Tag != pair.tag || entry.Value != pair.value || entry.ValuePrev != previous {
			return nil, fmt.Errorf("%w: value link broken", ErrLedgerMismatch)
		}
		previous = index
		if _, ok := wanted[index]; !ok {
			return nil, fmt.Errorf("%w: value chain contains stale entry", ErrLedgerMismatch)
		}
	}
	return seen, nil
}

func (p *PostingPlane) ExportPlane() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	envelope := exportEnvelope{
		Magic: exportMagic, Format: exportFormat, Limits: p.limits, Epoch: p.epoch,
		FactSeq: p.factSeq, SegmentSeq: p.segmentSeq, ActiveSegment: p.activeID,
		Tombstones: p.tombCount, Stats: p.snapshotStatsLocked(),
		Tags: append([]string(nil), p.tags...), Values: append([]string(nil), p.values...),
	}
	for _, object := range p.objects {
		state := ObjectActive
		if object.State == objectStateRetired {
			state = ObjectRetired
		}
		envelope.Objects = append(envelope.Objects, exportObject{
			ID: object.ID, State: state, Tags: int(object.Tags),
			Generation: uint64(object.Generation), Seq: uint64(object.Seq),
		})
	}
	segmentIDs := make([]uint64, 0, len(p.segments))
	for id := range p.segments {
		segmentIDs = append(segmentIDs, id)
	}
	sort.Slice(segmentIDs, func(i, j int) bool { return segmentIDs[i] < segmentIDs[j] })
	for _, id := range segmentIDs {
		segment := p.segments[id]
		dto := exportSegment{ID: segment.ID, Generation: segment.Generation, State: segment.State, Facts: make([]exportFact, 0, len(segment.Facts))}
		for _, item := range segment.Facts {
			dto.Facts = append(dto.Facts, exportFact{
				Version: item.Version, Segment: uint64(item.Segment), Generation: uint64(item.Generation),
				Object: item.Object, Tag: item.Tag, Value: item.Value, Kind: item.Kind,
			})
		}
		envelope.Segments = append(envelope.Segments, dto)
	}
	keys := make([]objectTagKey, 0, len(p.current))
	for key := range p.current {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].tag != keys[j].tag {
			return keys[i].tag < keys[j].tag
		}
		return keys[i].object < keys[j].object
	})
	for _, key := range keys {
		entry := p.entries[p.current[key]]
		envelope.Current = append(envelope.Current, exportCurrent{
			Object: key.object, Tag: key.tag, Value: entry.Value, Kind: entry.Kind,
			Version: entry.Version, Segment: uint64(entry.Segment), Generation: uint64(entry.Generation),
		})
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadExport, err)
	}
	return data, nil
}

func (p *PostingPlane) LoadPlane(data []byte) error {
	if len(data) == 0 {
		return ErrBadExport
	}
	var envelope exportEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrBadExport, err)
	}
	if err := validateExportEnvelope(&envelope); err != nil {
		return err
	}
	candidate, err := planeFromExport(&envelope)
	if err != nil {
		return err
	}
	if err := candidate.ValidatePostings(); err != nil {
		return fmt.Errorf("%w: %v", ErrBadExport, err)
	}

	p.mu.Lock()
	p.limits = candidate.limits
	p.epoch = candidate.epoch
	p.factSeq = candidate.factSeq
	p.segmentSeq = candidate.segmentSeq
	p.activeID = candidate.activeID
	p.tombCount = candidate.tombCount
	p.objects = candidate.objects
	p.objectByID = candidate.objectByID
	p.tags = candidate.tags
	p.tagByKey = candidate.tagByKey
	p.cards = candidate.cards
	p.tagHead = candidate.tagHead
	p.values = candidate.values
	p.valueByKey = candidate.valueByKey
	p.valueHead = candidate.valueHead
	p.segments = candidate.segments
	p.entries = candidate.entries
	p.current = candidate.current
	p.stats = candidate.stats
	p.mu.Unlock()
	return nil
}

func validateExportEnvelope(e *exportEnvelope) error {
	if e.Magic != exportMagic || e.Format != exportFormat {
		return fmt.Errorf("%w: unknown export header", ErrBadExport)
	}
	if !validPostingLimits(e.Limits) || e.Epoch == 0 || e.FactSeq == 0 || e.SegmentSeq == 0 {
		return fmt.Errorf("%w: invalid counters or limits", ErrBadExport)
	}
	objectIDs := make(map[string]struct{}, len(e.Objects))
	for index, object := range e.Objects {
		if object.ID == "" || object.Seq != uint64(index+1) {
			return fmt.Errorf("%w: invalid object sequence", ErrBadExport)
		}
		if _, exists := objectIDs[object.ID]; exists {
			return fmt.Errorf("%w: duplicate object", ErrBadExport)
		}
		objectIDs[object.ID] = struct{}{}
		if object.Generation == 0 || object.Generation > e.Epoch {
			return fmt.Errorf("%w: object generation out of range", ErrBadExport)
		}
	}
	tagNames := make(map[string]struct{}, len(e.Tags))
	for _, tag := range e.Tags {
		if tag == "" {
			return fmt.Errorf("%w: empty tag", ErrBadExport)
		}
		if _, exists := tagNames[tag]; exists {
			return fmt.Errorf("%w: duplicate tag", ErrBadExport)
		}
		tagNames[tag] = struct{}{}
	}
	valueNames := make(map[string]struct{}, len(e.Values))
	for _, value := range e.Values {
		if _, exists := valueNames[value]; exists {
			return fmt.Errorf("%w: duplicate value", ErrBadExport)
		}
		valueNames[value] = struct{}{}
	}

	segmentIDs := make(map[uint64]struct{}, len(e.Segments))
	versions := make(map[uint64]struct{})
	activeState := ""
	for _, segment := range e.Segments {
		if segment.ID == 0 || segment.ID >= e.SegmentSeq || segment.Generation == 0 || segment.Generation > e.Epoch {
			return fmt.Errorf("%w: invalid segment counters", ErrBadExport)
		}
		if _, exists := segmentIDs[segment.ID]; exists {
			return fmt.Errorf("%w: duplicate segment", ErrBadExport)
		}
		segmentIDs[segment.ID] = struct{}{}
		switch segment.State {
		case SegmentOpen, SegmentSealed, SegmentMerged:
		default:
			return fmt.Errorf("%w: invalid segment state", ErrBadExport)
		}
		if segment.ID == e.ActiveSegment {
			activeState = segment.State
		}
		for _, item := range segment.Facts {
			if item.Version == 0 {
				return fmt.Errorf("%w: invalid fact version", ErrBadExport)
			}
			if _, exists := versions[item.Version]; exists {
				return fmt.Errorf("%w: duplicate fact version", ErrBadExport)
			}
			versions[item.Version] = struct{}{}
			if int(item.Object) >= len(e.Objects) || int(item.Tag) >= len(e.Tags) || int(item.Value) >= len(e.Values) {
				return fmt.Errorf("%w: fact reference out of range", ErrBadExport)
			}
			if item.Segment != segment.ID || item.Generation != segment.Generation || (item.Kind != factLive && item.Kind != factTombstone) {
				return fmt.Errorf("%w: invalid fact ownership", ErrBadExport)
			}
		}
	}
	if e.ActiveSegment != 0 && activeState != SegmentOpen {
		return fmt.Errorf("%w: active fence invalid", ErrBadExport)
	}

	currentKeys := make(map[objectTagKey]struct{}, len(e.Current))
	tombstones := 0
	for _, current := range e.Current {
		key := objectTagKey{object: current.Object, tag: current.Tag}
		if int(current.Object) >= len(e.Objects) || int(current.Tag) >= len(e.Tags) || int(current.Value) >= len(e.Values) {
			return fmt.Errorf("%w: current reference out of range", ErrBadExport)
		}
		if _, exists := currentKeys[key]; exists {
			return fmt.Errorf("%w: duplicate current key", ErrBadExport)
		}
		currentKeys[key] = struct{}{}
		if _, exists := versions[current.Version]; !exists {
			return fmt.Errorf("%w: current version absent", ErrBadExport)
		}
		if current.Kind == factTombstone {
			tombstones++
		} else if current.Kind != factLive {
			return fmt.Errorf("%w: invalid current kind", ErrBadExport)
		}
	}
	if tombstones != e.Tombstones {
		return fmt.Errorf("%w: tombstone counter mismatch", ErrBadExport)
	}
	return nil
}

func planeFromExport(e *exportEnvelope) (*PostingPlane, error) {
	plane := NewPostingPlane(e.Limits)
	plane.epoch = e.Epoch
	plane.factSeq = e.FactSeq
	plane.segmentSeq = e.SegmentSeq
	plane.activeID = e.ActiveSegment
	plane.tombCount = e.Tombstones
	plane.stats = e.Stats
	plane.tags = append([]string(nil), e.Tags...)
	plane.values = append([]string(nil), e.Values...)
	plane.cards = make([]uint32, len(e.Tags))
	plane.tagHead = make([]uint32, len(e.Tags))
	for i := range plane.tagHead {
		plane.tagHead[i] = invalidLink
	}
	for index, tag := range plane.tags {
		plane.tagByKey[tag] = uint32(index)
	}
	for index, value := range plane.values {
		plane.valueByKey[value] = uint32(index)
	}
	for _, object := range e.Objects {
		plane.objectByID[object.ID] = uint32(len(plane.objects))
		state := objectStateActive
		if object.State == ObjectRetired {
			state = objectStateRetired
		}
		plane.objects = append(plane.objects, objectRecord{
			ID: object.ID, State: state, Tags: uint32(object.Tags),
			Generation: uint32(object.Generation), Seq: uint32(object.Seq),
		})
	}
	for _, exportedSegment := range e.Segments {
		segment := &segmentState{ID: exportedSegment.ID, Generation: exportedSegment.Generation, State: exportedSegment.State}
		for _, item := range exportedSegment.Facts {
			segment.Facts = append(segment.Facts, fact{
				Version: item.Version, Segment: uint32(item.Segment), Generation: uint32(item.Generation),
				Object: item.Object, Tag: item.Tag, Value: item.Value, Kind: item.Kind,
			})
		}
		plane.segments[segment.ID] = segment
	}
	for _, current := range e.Current {
		index := uint32(len(plane.entries))
		plane.entries = append(plane.entries, currentEntry{
			Version: current.Version, Object: current.Object, Tag: current.Tag, Value: current.Value,
			Segment: uint32(current.Segment), Generation: uint32(current.Generation), Kind: current.Kind,
			TagPrev: invalidLink, TagNext: invalidLink, ValuePrev: invalidLink, ValueNext: invalidLink,
		})
		plane.current[objectTagKey{object: current.Object, tag: current.Tag}] = index
		if current.Kind == factLive && plane.objects[current.Object].State == objectStateActive {
			plane.cards[current.Tag]++
			plane.linkTagAtHeadLocked(index)
			plane.linkValueAtHeadLocked(index)
		}
	}
	return plane, nil
}

func (p *PostingPlane) availableActiveSegmentLocked() (*segmentState, error) {
	if p.activeID != 0 {
		if segment := p.segments[p.activeID]; segment != nil && segment.State == SegmentOpen {
			return segment, nil
		}
		p.activeID = 0
	}
	if len(p.segments) >= p.limits.MaxSegments {
		return nil, ErrSegmentCap
	}
	return nil, nil
}

func (p *PostingPlane) ensureActiveSegmentLocked() (*segmentState, error) {
	if segment, err := p.availableActiveSegmentLocked(); err != nil {
		return nil, err
	} else if segment != nil {
		return segment, nil
	}
	if p.activeID != 0 {
		if segment := p.segments[p.activeID]; segment != nil && segment.State == SegmentOpen {
			return segment, nil
		}
		p.activeID = 0
	}
	if len(p.segments) >= p.limits.MaxSegments {
		return nil, ErrSegmentCap
	}
	id := p.segmentSeq
	p.segmentSeq++
	segment := &segmentState{ID: id, Generation: p.epoch, State: SegmentOpen}
	p.segments[id] = segment
	p.activeID = id
	return segment, nil
}

func (p *PostingPlane) internTagLocked(tag string) uint32 {
	if id, ok := p.tagByKey[tag]; ok {
		return id
	}
	id := uint32(len(p.tags))
	p.tagByKey[tag] = id
	p.tags = append(p.tags, tag)
	p.cards = append(p.cards, 0)
	p.tagHead = append(p.tagHead, invalidLink)
	return id
}

func (p *PostingPlane) internValueLocked(value string) uint32 {
	if id, ok := p.valueByKey[value]; ok {
		return id
	}
	id := uint32(len(p.values))
	p.valueByKey[value] = id
	p.values = append(p.values, value)
	return id
}

func (p *PostingPlane) linkTagAtHeadLocked(index uint32) {
	entry := &p.entries[index]
	entry.TagPrev = invalidLink
	entry.TagNext = p.tagHead[entry.Tag]
	if p.tagHead[entry.Tag] != invalidLink {
		p.entries[p.tagHead[entry.Tag]].TagPrev = index
	}
	p.tagHead[entry.Tag] = index
}

func (p *PostingPlane) unlinkTagLocked(index uint32) {
	entry := &p.entries[index]
	if entry.TagPrev != invalidLink {
		p.entries[entry.TagPrev].TagNext = entry.TagNext
	} else {
		p.tagHead[entry.Tag] = entry.TagNext
	}
	if entry.TagNext != invalidLink {
		p.entries[entry.TagNext].TagPrev = entry.TagPrev
	}
	entry.TagPrev = invalidLink
	entry.TagNext = invalidLink
}

func (p *PostingPlane) linkValueAtHeadLocked(index uint32) {
	entry := &p.entries[index]
	pair := valuePairKey{tag: entry.Tag, value: entry.Value}
	head, exists := p.valueHead[pair]
	next := invalidLink
	if exists {
		next = head
	}
	entry.ValuePrev = invalidLink
	entry.ValueNext = next
	if exists {
		p.entries[head].ValuePrev = index
	}
	p.valueHead[pair] = index
}

func (p *PostingPlane) unlinkValueLocked(index uint32) {
	entry := &p.entries[index]
	pair := valuePairKey{tag: entry.Tag, value: entry.Value}
	if entry.ValuePrev != invalidLink {
		p.entries[entry.ValuePrev].ValueNext = entry.ValueNext
	} else if entry.ValueNext != invalidLink {
		p.valueHead[pair] = entry.ValueNext
	} else {
		delete(p.valueHead, pair)
	}
	if entry.ValueNext != invalidLink {
		p.entries[entry.ValueNext].ValuePrev = entry.ValuePrev
	}
	entry.ValuePrev = invalidLink
	entry.ValueNext = invalidLink
}

func (p *PostingPlane) postingViewLocked(item fact) Posting {
	state := PostingLive
	if item.Kind == factTombstone {
		state = PostingTombstoned
	}
	return Posting{
		ObjectID: p.objects[item.Object].ID, Tag: p.tags[item.Tag], Value: p.values[item.Value],
		State: state, Segment: uint64(item.Segment), Generation: uint64(item.Generation),
	}
}

func validPostingLimits(limits PostingLimits) bool {
	return limits.MaxObjects > 0 && limits.MaxCardsPerTag > 0 &&
		limits.MaxSegments > 0 && limits.MaxPostingBytes > 0
}

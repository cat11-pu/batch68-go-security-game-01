package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"sync"
)

// Errors reported by the contract gate.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrSlotExists      = errors.New("contract slot already open")
	ErrSlotMissing     = errors.New("contract slot is not open")
	ErrSlotFrozen      = errors.New("contract slot is frozen")
	ErrRevisionExists  = errors.New("contract revision already retained")
	ErrRevisionMissing = errors.New("contract revision is not retained")
	ErrTagConflict     = errors.New("field tag conflicts with a retained tag")
	ErrModeViolation   = errors.New("contract violates the slot compatibility mode")
	ErrRingFull        = errors.New("revision ring capacity exhausted")
	ErrSlotCap         = errors.New("contract slot capacity exhausted")
	ErrNotServing      = errors.New("contract revision is not serving")
	ErrBadRingState    = errors.New("malformed ring state payload")
)

// Compatibility modes adopted by a contract slot.
const (
	ModeBackward = "backward"
	ModeForward  = "forward"
	ModeFull     = "full"
)

// Contract states kept inside the revision ring.
const (
	ContractStaged   = "staged"
	ContractServing  = "serving"
	ContractDraining = "draining"
	ContractEvicted  = "evicted"
)

// Slot states kept by the gate.
const (
	SlotOpen   = "open"
	SlotFrozen = "frozen"
)

const (
	ringEnvelopeFormat = "gsb.schema-compat.ring/envelope-v1"
	ringFileVersion    = 1
)

// GateLimits bounds one contract gate. MaxTagCompares is the number of field
// tag comparisons one admission may inspect.
type GateLimits struct {
	MaxSlots            int
	MaxContractsPerSlot int
	MaxFields           int
	MaxTagCompares      int
}

// Field is one field of a contract revision. Tag is the wire tag and Required
// marks fields a reader cannot omit.
type Field struct {
	Name     string
	Tag      int
	Required bool
}

// SlotView is the externally visible state of one contract slot.
type SlotView struct {
	Topic    string
	Mode     string
	State    string
	Serving  int
	Retained int
	Draining int
	Sealed   bool
}

// ContractView is the externally visible state of one retained revision.
type ContractView struct {
	Topic       string
	Revision    int
	Fields      int
	Tags        int
	Fingerprint string
	State       string
	Admitted    bool
}

// AdmissionReport is the disposition of one compatibility check. Missing holds
// serving tags the candidate dropped, Added holds candidate tags the serving
// revision lacks, and Compared never exceeds the configured tag budget.
type AdmissionReport struct {
	Topic         string
	Revision      int
	Admitted      bool
	Missing       []int
	Added         []int
	RequiredAdded int
	Compared      int
}

// GateStats counts the activity of one contract gate.
type GateStats struct {
	Slots     int
	Contracts int
	Serving   int
	Draining  int
	Frozen    int
	Admitted  int
	Rejected  int
	Evictions int
	Compares  int64
}

// CompatGate admits contract revisions into per-topic revision rings according
// to the compatibility mode of the slot.
type CompatGate struct {
	cfg   GateLimits
	mu    sync.Mutex
	slots map[string]*slotEntry
	names map[string]string
	stats GateStats
}

// slotEntry keeps the revision ring of one contract slot and the state that is
// not part of its public view.
type slotEntry struct {
	topic     string
	mode      string
	frozen    bool
	serving   int
	draining  int
	order     []int
	contracts map[int]*contractEntry
}

// contractEntry keeps one retained revision and its sorted field ledger.
type contractEntry struct {
	revision int
	state    string
	fields   []fieldRecord
}

type fieldRecord struct {
	name     string
	tag      int
	required bool
}

type ringEnvelope struct {
	Format   string          `json:"format"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type ringFile struct {
	Version int           `json:"version"`
	Limits  GateLimits    `json:"limits"`
	Stats   GateStats     `json:"stats"`
	Slots   []ringSlotDTO `json:"slots"`
}

type ringSlotDTO struct {
	Topic     string            `json:"topic"`
	Mode      string            `json:"mode"`
	State     string            `json:"state"`
	Serving   int               `json:"serving"`
	Draining  int               `json:"draining"`
	Contracts []ringContractDTO `json:"contracts"`
}

type ringContractDTO struct {
	Revision    int     `json:"revision"`
	State       string  `json:"state"`
	Fields      []Field `json:"fields"`
	Fingerprint string  `json:"fingerprint"`
	Admitted    bool    `json:"admitted"`
}

type restoredRing struct {
	cfg   GateLimits
	stats GateStats
	slots map[string]*slotEntry
	names map[string]string
}

// NewCompatGate builds an empty gate with the given bounds.
func NewCompatGate(cfg GateLimits) *CompatGate {
	return &CompatGate{
		cfg:   cfg,
		slots: make(map[string]*slotEntry),
		names: make(map[string]string),
	}
}

// ApplyLimits replaces the bounds of the gate without discarding open slots.
func (g *CompatGate) ApplyLimits(cfg GateLimits) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !validGateLimits(cfg) {
		return fmt.Errorf("%w: all limits must be positive", ErrInvalidArgument)
	}
	g.cfg = cfg
	return nil
}

// Limits returns the bounds the gate was built with.
func (g *CompatGate) Limits() GateLimits {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// OpenSlot opens one contract slot under a compatibility mode. A fresh slot
// serves no revision and retains no contract.
func (g *CompatGate) OpenSlot(topic, mode string) (SlotView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if topic == "" {
		return SlotView{}, fmt.Errorf("%w: topic is empty", ErrInvalidArgument)
	}
	if !validMode(mode) {
		return SlotView{}, fmt.Errorf("%w: unsupported mode %q", ErrInvalidArgument, mode)
	}
	if !validGateLimits(g.cfg) {
		return SlotView{}, fmt.Errorf("%w: gate limits are invalid", ErrInvalidArgument)
	}
	if _, exists := g.slots[topic]; exists {
		return SlotView{}, ErrSlotExists
	}
	if len(g.slots) >= g.cfg.MaxSlots {
		return SlotView{}, ErrSlotCap
	}

	slot := &slotEntry{
		topic:     topic,
		mode:      mode,
		contracts: make(map[int]*contractEntry),
	}
	g.slots[topic] = slot
	return slot.view(), nil
}

// Slot reports the public view of one contract slot.
func (g *CompatGate) Slot(topic string) (SlotView, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return SlotView{}, false
	}
	return slot.view(), true
}

// Slots lists every open contract slot in topic order.
func (g *CompatGate) Slots() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	topics := make([]string, 0, len(g.slots))
	for topic := range g.slots {
		topics = append(topics, topic)
	}
	sort.Strings(topics)
	return topics
}

// Mode reports the compatibility mode adopted by one contract slot.
func (g *CompatGate) Mode(topic string) (string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return "", false
	}
	return slot.mode, true
}

// FreezeSlot seals one contract slot so that no revision can be submitted,
// promoted, drained or evicted afterwards.
func (g *CompatGate) FreezeSlot(topic string) (SlotView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	slot, ok := g.slots[topic]
	if !ok {
		return SlotView{}, ErrSlotMissing
	}
	slot.frozen = true
	return slot.view(), nil
}

// Stats reports the counters of the gate. Gauges are recomputed from the same
// slot and revision maps used by every mutation.
func (g *CompatGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.statsLocked()
}

func (g *CompatGate) statsLocked() GateStats {
	stats := g.stats
	stats.Slots = len(g.slots)
	stats.Contracts = 0
	stats.Serving = 0
	stats.Draining = 0
	stats.Frozen = 0
	for _, slot := range g.slots {
		stats.Contracts += len(slot.contracts)
		if slot.serving != 0 {
			stats.Serving++
		}
		stats.Draining += slot.draining
		if slot.frozen {
			stats.Frozen++
		}
	}
	return stats
}

// ExportRing serializes the slots, compatibility modes, revision rings, field
// tags and counters as an opaque byte string.
func (g *CompatGate) ExportRing() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	file := g.ringFileLocked()
	payload, err := json.Marshal(file)
	if err != nil {
		return nil, fmt.Errorf("encode ring state: %w", err)
	}
	sum := sha256.Sum256(payload)
	envelope := ringEnvelope{
		Format:   ringEnvelopeFormat,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode ring envelope: %w", err)
	}
	return data, nil
}

// LoadRing replaces the whole gate state with an exported payload after
// validating all of it. A malformed payload leaves the gate untouched.
func (g *CompatGate) LoadRing(data []byte) error {
	restored, err := decodeRingPayload(data)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = restored.cfg
	g.stats = restored.stats
	g.slots = restored.slots
	g.names = restored.names
	return nil
}

func (g *CompatGate) ringFileLocked() ringFile {
	topics := make([]string, 0, len(g.slots))
	for topic := range g.slots {
		topics = append(topics, topic)
	}
	sort.Strings(topics)

	file := ringFile{
		Version: ringFileVersion,
		Limits:  g.cfg,
		Stats:   g.statsLocked(),
		Slots:   make([]ringSlotDTO, 0, len(topics)),
	}
	for _, topic := range topics {
		slot := g.slots[topic]
		dto := ringSlotDTO{
			Topic:     slot.topic,
			Mode:      slot.mode,
			State:     SlotOpen,
			Serving:   slot.serving,
			Draining:  slot.draining,
			Contracts: make([]ringContractDTO, 0, len(slot.order)),
		}
		if slot.frozen {
			dto.State = SlotFrozen
		}
		for _, revision := range slot.order {
			contract := slot.contracts[revision]
			fields := make([]Field, len(contract.fields))
			for i, field := range contract.fields {
				fields[i] = Field{Name: field.name, Tag: field.tag, Required: field.required}
			}
			dto.Contracts = append(dto.Contracts, ringContractDTO{
				Revision:    contract.revision,
				State:       contract.state,
				Fields:      fields,
				Fingerprint: fingerprintFields(contract.fields),
				Admitted:    true,
			})
		}
		file.Slots = append(file.Slots, dto)
	}
	return file
}

func decodeRingPayload(data []byte) (*restoredRing, error) {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrBadRingState, fmt.Sprintf(format, args...))
	}
	if len(data) == 0 {
		return nil, bad("empty payload")
	}

	var envelope ringEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, bad("invalid envelope: %v", err)
	}
	if envelope.Format != ringEnvelopeFormat || len(envelope.Payload) == 0 || envelope.Checksum == "" {
		return nil, bad("unsupported ring envelope")
	}
	expectedSum := sha256.Sum256(envelope.Payload)
	checksum, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(checksum) != sha256.Size || subtleCompare(checksum, expectedSum[:]) != 1 {
		return nil, bad("ring checksum mismatch")
	}

	var file ringFile
	if err := json.Unmarshal(envelope.Payload, &file); err != nil {
		return nil, bad("invalid ring file: %v", err)
	}
	if file.Version != ringFileVersion || !validGateLimits(file.Limits) {
		return nil, bad("unsupported ring version or limits")
	}
	if len(file.Slots) > file.Limits.MaxSlots {
		return nil, bad("slot count exceeds limits")
	}
	if file.Stats.Admitted < 0 || file.Stats.Rejected < 0 || file.Stats.Evictions < 0 || file.Stats.Compares < 0 {
		return nil, bad("negative activity counter")
	}

	restored := &restoredRing{
		cfg:   file.Limits,
		stats: file.Stats,
		slots: make(map[string]*slotEntry, len(file.Slots)),
		names: make(map[string]string),
	}
	seenTopics := make(map[string]struct{}, len(file.Slots))
	totalContracts := 0

	for _, slotDTO := range file.Slots {
		topic := slotDTO.Topic
		if topic == "" {
			return nil, bad("empty slot topic")
		}
		if _, duplicate := seenTopics[topic]; duplicate {
			return nil, bad("duplicate slot topic %q", topic)
		}
		seenTopics[topic] = struct{}{}
		if !validMode(slotDTO.Mode) {
			return nil, bad("invalid mode %q for %q", slotDTO.Mode, topic)
		}
		if slotDTO.State != SlotOpen && slotDTO.State != SlotFrozen {
			return nil, bad("invalid slot state %q", slotDTO.State)
		}
		if slotDTO.Serving < 0 || slotDTO.Draining < 0 {
			return nil, bad("negative slot pointer")
		}
		if len(slotDTO.Contracts) > file.Limits.MaxContractsPerSlot {
			return nil, bad("contract count exceeds slot limit")
		}

		slot := &slotEntry{
			topic:     topic,
			mode:      slotDTO.Mode,
			frozen:    slotDTO.State == SlotFrozen,
			serving:   slotDTO.Serving,
			draining:  slotDTO.Draining,
			order:     make([]int, 0, len(slotDTO.Contracts)),
			contracts: make(map[int]*contractEntry, len(slotDTO.Contracts)),
		}
		seenRevisions := make(map[int]struct{}, len(slotDTO.Contracts))
		servingStates := 0
		drainingStates := 0

		for _, contractDTO := range slotDTO.Contracts {
			revision := contractDTO.Revision
			if revision <= 0 {
				return nil, bad("invalid revision %d", revision)
			}
			if _, duplicate := seenRevisions[revision]; duplicate {
				return nil, bad("duplicate revision %d in %q", revision, topic)
			}
			seenRevisions[revision] = struct{}{}
			if contractDTO.State != ContractStaged &&
				contractDTO.State != ContractServing &&
				contractDTO.State != ContractDraining {
				return nil, bad("invalid contract state %q", contractDTO.State)
			}
			if !contractDTO.Admitted {
				return nil, bad("retained revision %d is not admitted", revision)
			}
			records, err := normalizeFields(restored.names, contractDTO.Fields, file.Limits.MaxFields)
			if err != nil {
				return nil, bad("revision %d fields: %v", revision, err)
			}
			if contractDTO.Fingerprint != "" && contractDTO.Fingerprint != fingerprintFields(records) {
				return nil, bad("fingerprint mismatch for revision %d", revision)
			}

			slot.contracts[revision] = &contractEntry{
				revision: revision,
				state:    contractDTO.State,
				fields:   records,
			}
			slot.order = append(slot.order, revision)
			switch contractDTO.State {
			case ContractServing:
				servingStates++
			case ContractDraining:
				drainingStates++
			}
		}

		if slotDTO.Serving != 0 {
			servingContract, ok := slot.contracts[slotDTO.Serving]
			if !ok || servingContract.state != ContractServing || servingStates != 1 {
				return nil, bad("serving pointer is inconsistent in %q", topic)
			}
		} else if servingStates != 0 {
			return nil, bad("serving contract without serving pointer in %q", topic)
		}
		if slotDTO.Draining != drainingStates {
			return nil, bad("draining reference count mismatch in %q", topic)
		}

		restored.slots[topic] = slot
		totalContracts += len(slot.order)
	}

	wantServingSlots := 0
	wantDraining := 0
	wantFrozen := 0
	for _, slot := range restored.slots {
		if slot.serving != 0 {
			wantServingSlots++
		}
		wantDraining += slot.draining
		if slot.frozen {
			wantFrozen++
		}
	}
	if file.Stats.Slots != len(restored.slots) ||
		file.Stats.Contracts != totalContracts ||
		file.Stats.Serving != wantServingSlots ||
		file.Stats.Draining != wantDraining ||
		file.Stats.Frozen != wantFrozen {
		return nil, bad("stats do not match the ring ledger")
	}
	return restored, nil
}

func subtleCompare(a, b []byte) int {
	if len(a) != len(b) {
		return -1
	}
	var result byte
	for i := range a {
		result |= a[i] ^ b[i]
	}
	if result == 0 {
		return 1
	}
	return 0
}

func validMode(mode string) bool {
	switch mode {
	case ModeBackward, ModeForward, ModeFull:
		return true
	default:
		return false
	}
}

func validGateLimits(cfg GateLimits) bool {
	return cfg.MaxSlots > 0 &&
		cfg.MaxContractsPerSlot > 0 &&
		cfg.MaxFields > 0 &&
		cfg.MaxTagCompares > 0
}

func normalizeFields(names map[string]string, fields []Field, maxFields int) ([]fieldRecord, error) {
	if len(fields) == 0 {
		return nil, fmt.Errorf("%w: at least one field is required", ErrInvalidArgument)
	}
	if len(fields) > maxFields {
		return nil, fmt.Errorf("%w: field count %d exceeds limit %d", ErrInvalidArgument, len(fields), maxFields)
	}

	records := make([]fieldRecord, len(fields))
	for i, field := range fields {
		if field.Tag <= 0 {
			return nil, fmt.Errorf("%w: tag %d must be positive", ErrTagConflict, field.Tag)
		}
		name := field.Name
		if names != nil {
			if canonical, ok := names[name]; ok {
				name = canonical
			} else {
				names[name] = name
			}
		}
		records[i] = fieldRecord{name: name, tag: field.Tag, required: field.Required}
	}

	sort.Slice(records, func(i, j int) bool {
		return records[i].tag < records[j].tag
	})
	for i := 1; i < len(records); i++ {
		if records[i-1].tag == records[i].tag {
			return nil, fmt.Errorf("%w: tag %d is duplicated", ErrTagConflict, records[i].tag)
		}
	}
	return records, nil
}

func fingerprintFields(fields []fieldRecord) string {
	hash := fnv.New64a()
	for _, field := range fields {
		fmt.Fprintf(hash, "%d:%s:%d:%t;", len(field.name), field.name, field.tag, field.required)
	}
	return strconv.FormatUint(hash.Sum64(), 16)
}

func (slot *slotEntry) view() SlotView {
	state := SlotOpen
	if slot.frozen {
		state = SlotFrozen
	}
	return SlotView{
		Topic:    slot.topic,
		Mode:     slot.mode,
		State:    state,
		Serving:  slot.serving,
		Retained: len(slot.contracts),
		Draining: slot.draining,
		Sealed:   slot.frozen,
	}
}

func (contract *contractEntry) view(topic string) ContractView {
	return ContractView{
		Topic:       topic,
		Revision:    contract.revision,
		Fields:      len(contract.fields),
		Tags:        len(contract.fields),
		Fingerprint: fingerprintFields(contract.fields),
		State:       contract.state,
		Admitted:    true,
	}
}

func evaluateAdmission(mode, topic string, revision int, serving *contractEntry, candidate []fieldRecord) AdmissionReport {
	report := AdmissionReport{Topic: topic, Revision: revision, Admitted: true}
	if serving == nil {
		report.Added = make([]int, 0, len(candidate))
		for _, field := range candidate {
			report.Added = append(report.Added, field.tag)
		}
		return report
	}

	servingIndex := make(map[int]fieldRecord, len(serving.fields))
	for _, field := range serving.fields {
		servingIndex[field.tag] = field
	}
	candidateIndex := make(map[int]fieldRecord, len(candidate))
	for _, field := range candidate {
		candidateIndex[field.tag] = field
	}

	requiredRelaxed := false
	for _, oldField := range serving.fields {
		report.Compared++
		newField, exists := candidateIndex[oldField.tag]
		if !exists {
			report.Missing = append(report.Missing, oldField.tag)
			continue
		}
		if oldField.required && !newField.required {
			requiredRelaxed = true
		}
	}
	for _, newField := range candidate {
		if _, exists := servingIndex[newField.tag]; !exists {
			report.Added = append(report.Added, newField.tag)
			if newField.required {
				report.RequiredAdded++
			}
		}
	}

	switch mode {
	case ModeBackward:
		report.Admitted = len(report.Missing) == 0 && !requiredRelaxed
	case ModeForward:
		report.Admitted = report.RequiredAdded == 0
	case ModeFull:
		report.Admitted = len(report.Missing) == 0 && !requiredRelaxed && report.RequiredAdded == 0
	default:
		report.Admitted = false
	}
	return report
}

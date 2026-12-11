package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the partition ownership ledger.
var (
	ErrConfig          = errors.New("invalid ownership ledger config")
	ErrArgument        = errors.New("invalid ownership ledger argument")
	ErrBrokerExists    = errors.New("broker already registered")
	ErrBrokerNotFound  = errors.New("unknown broker")
	ErrBrokerLimit     = errors.New("broker budget exhausted")
	ErrPartitionExists = errors.New("partition already created")
	ErrPartitionLimit  = errors.New("partition budget exhausted")
	ErrPartitionMiss   = errors.New("unknown partition")
	ErrSameBroker      = errors.New("partition already lives on that broker")
	ErrHandoverLimit   = errors.New("handover plan budget exhausted")
	ErrPlanNotFound    = errors.New("unknown handover plan")
	ErrStaleEpoch      = errors.New("stale ownership epoch")
	ErrSealed          = errors.New("partition sealed at that epoch")
	ErrSnapshot        = errors.New("malformed ownership ledger snapshot")
	ErrInvariant       = errors.New("ownership ledger invariant violated")
)

// Config bounds one partition ownership ledger.
type Config struct {
	MaxBrokers    int // brokers that may be registered at once
	MaxPartitions int // partitions the ledger may hold
	MaxHandovers  int // handover plans that may stay open at once
	MaxScan       int // entries one operation may inspect
}

// BrokerView reports one registered broker. Revision is the ledger revision at
// which the broker last changed.
type BrokerView struct {
	Broker     string
	Partitions int
	Revision   uint64
}

// PartitionView reports one partition and its current ownership.
type PartitionView struct {
	Partition   string
	Owner       string
	Epoch       uint64
	Offset      uint64
	Sealed      bool
	SealedEpoch uint64
	Revision    uint64
}

// OwnershipView is the owner and the ownership epoch of one partition. The two
// fields are always reported as a pair.
type OwnershipView struct {
	Partition string
	Owner     string
	Epoch     uint64
}

// AppendReceipt is the outcome of one accepted append.
type AppendReceipt struct {
	Partition string
	Broker    string
	Epoch     uint64
	Offset    uint64
	Scanned   int
	Revision  uint64
}

// SealReceipt is the outcome of one accepted seal.
type SealReceipt struct {
	Partition string
	Epoch     uint64
	Watermark uint64
	Sealed    int
	Scanned   int
	Revision  uint64
}

// HandoverPlan is one prepared, not yet committed ownership handover.
type HandoverPlan struct {
	ID        uint64
	Partition string
	From      string
	To        string
	Epoch     uint64
	Revision  uint64
}

// HandoverReport is the outcome of one accepted handover.
type HandoverReport struct {
	ID        uint64
	Partition string
	From      string
	To        string
	Epoch     uint64
	Moved     int
	Scanned   int
	Revision  uint64
}

// Summary reports the shape of the ownership ledger.
type Summary struct {
	Brokers    int
	Partitions int
	OpenPlans  int
	Sealed     int
	Offset     uint64
	Revision   uint64
}

// Stats counts the activity of one ownership ledger.
type Stats struct {
	Registered int64
	Created    int64
	Appended   int64
	Handovers  int64
	Seals      int64
	Rejected   int64
	Restores   int64
	Brokers    int
	Partitions int
	OpenPlans  int
	Offset     uint64
	Revision   uint64
}

// brokerRow is one registered broker and the partitions it currently owns.
type brokerRow struct {
	broker     string
	partitions map[string]struct{}
	revision   uint64
}

// partitionRow is one partition with its ownership pair, applied offset and
// sealed epoch.
type partitionRow struct {
	partition   string
	owner       string
	epoch       uint64
	offset      uint64
	sealed      bool
	sealedEpoch uint64
	revision    uint64
}

// handoverRow is one open two-phase ownership handover.
type handoverRow struct {
	id        uint64
	partition string
	from      string
	to        string
	epoch     uint64
	revision  uint64
}

// PartitionOwnershipLedger arbitrates the partition table and the broker index.
type PartitionOwnershipLedger struct {
	cfg Config

	mu          sync.Mutex
	revision    uint64
	nextPlan    uint64
	sealedCount int
	brokers     map[string]*brokerRow
	partitions  map[string]*partitionRow
	plans       map[uint64]*handoverRow
	stats       Stats
	lastAppend  AppendReceipt
	lastMove    HandoverReport
	lastSeal    SealReceipt
}

const snapshotKind = "gsb/batch68-go-infra-broker-partition-reassign"
const snapshotVersion = 1

type brokerSnapshot struct {
	Broker     string   `json:"broker"`
	Partitions []string `json:"partitions"`
	Revision   uint64   `json:"revision"`
}

type partitionSnapshot struct {
	Partition   string `json:"partition"`
	Owner       string `json:"owner"`
	Epoch       uint64 `json:"epoch"`
	Offset      uint64 `json:"offset"`
	Sealed      bool   `json:"sealed"`
	SealedEpoch uint64 `json:"sealedEpoch"`
	Revision    uint64 `json:"revision"`
}

type planSnapshot struct {
	ID        uint64 `json:"id"`
	Partition string `json:"partition"`
	From      string `json:"from"`
	To        string `json:"to"`
	Epoch     uint64 `json:"epoch"`
	Revision  uint64 `json:"revision"`
}

type snapshotPayload struct {
	Kind         string              `json:"kind"`
	Version      int                 `json:"version"`
	Config       Config              `json:"config"`
	Revision     uint64              `json:"revision"`
	NextPlan     uint64              `json:"nextPlan"`
	Brokers      []brokerSnapshot    `json:"brokers"`
	Partitions   []partitionSnapshot `json:"partitions"`
	Plans        []planSnapshot      `json:"plans"`
	Stats        Stats               `json:"stats"`
	LastAppend   AppendReceipt       `json:"lastAppend"`
	LastHandover HandoverReport      `json:"lastHandover"`
	LastSeal     SealReceipt         `json:"lastSeal"`
}

// NewPartitionOwnershipLedger builds an empty ownership ledger with the given
// bounds. The ledger starts at revision zero.
func NewPartitionOwnershipLedger(cfg Config) *PartitionOwnershipLedger {
	return &PartitionOwnershipLedger{
		cfg:        cfg,
		nextPlan:   1,
		brokers:    make(map[string]*brokerRow),
		partitions: make(map[string]*partitionRow),
		plans:      make(map[uint64]*handoverRow),
	}
}

// Config returns the bounds the ledger was built with.
func (l *PartitionOwnershipLedger) Config() Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

func compareStrings(left, right string) int {
	if left < right {
		return -1
	}
	if left > right {
		return 1
	}
	return 0
}

func validConfig(cfg Config) bool {
	return cfg.MaxBrokers > 0 && cfg.MaxPartitions > 0 && cfg.MaxHandovers > 0 && cfg.MaxScan > 0
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. A bound may be tightened below the current usage: existing brokers
// and partitions are kept, and later budget operations enforce the new bound.
func (l *PartitionOwnershipLedger) Configure(cfg Config) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !validConfig(cfg) {
		l.stats.Rejected++
		return fmt.Errorf("%w: all bounds must be positive", ErrConfig)
	}
	l.cfg = cfg
	return nil
}

// Revision reports the current revision.
func (l *PartitionOwnershipLedger) Revision() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.revision
}

func (l *PartitionOwnershipLedger) recordRejectionLocked(err error) error {
	l.stats.Rejected++
	return err
}

func (l *PartitionOwnershipLedger) advanceRevisionLocked() {
	l.revision++
	l.stats.Revision = l.revision
}

func (l *PartitionOwnershipLedger) syncCountsLocked() {
	l.stats.Brokers = len(l.brokers)
	l.stats.Partitions = len(l.partitions)
	l.stats.OpenPlans = len(l.plans)
	l.stats.Revision = l.revision
}

func sortedStringKeys[V any](values map[string]V) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

func sortedSet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	slices.Sort(out)
	return out
}

func brokerView(row *brokerRow) BrokerView {
	return BrokerView{Broker: row.broker, Partitions: len(row.partitions), Revision: row.revision}
}

func partitionView(row *partitionRow) PartitionView {
	return PartitionView{
		Partition:   row.partition,
		Owner:       row.owner,
		Epoch:       row.epoch,
		Offset:      row.offset,
		Sealed:      row.sealed,
		SealedEpoch: row.sealedEpoch,
		Revision:    row.revision,
	}
}

func ownershipView(row *partitionRow) OwnershipView {
	return OwnershipView{Partition: row.partition, Owner: row.owner, Epoch: row.epoch}
}

func planView(row *handoverRow) HandoverPlan {
	return HandoverPlan{
		ID:        row.id,
		Partition: row.partition,
		From:      row.from,
		To:        row.to,
		Epoch:     row.epoch,
		Revision:  row.revision,
	}
}

// RegisterBroker registers one broker.
func (l *PartitionOwnershipLedger) RegisterBroker(broker string) (BrokerView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if broker == "" {
		return BrokerView{}, l.recordRejectionLocked(ErrArgument)
	}
	if _, exists := l.brokers[broker]; exists {
		return BrokerView{}, l.recordRejectionLocked(ErrBrokerExists)
	}
	if len(l.brokers) >= l.cfg.MaxBrokers {
		return BrokerView{}, l.recordRejectionLocked(ErrBrokerLimit)
	}

	l.advanceRevisionLocked()
	row := &brokerRow{broker: broker, partitions: make(map[string]struct{}), revision: l.revision}
	l.brokers[broker] = row
	l.stats.Registered++
	l.syncCountsLocked()
	return brokerView(row), nil
}

// Broker reports one registered broker.
func (l *PartitionOwnershipLedger) Broker(broker string) (BrokerView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.brokers[broker]
	if !ok {
		return BrokerView{}, false
	}
	return brokerView(row), true
}

// Brokers lists every registered broker in ascending order.
func (l *PartitionOwnershipLedger) Brokers() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return sortedStringKeys(l.brokers)
}

// BrokerCount reports how many brokers are registered.
func (l *PartitionOwnershipLedger) BrokerCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.brokers)
}

// CreatePartition creates one partition with an initial owner. The initial
// ownership epoch is one.
func (l *PartitionOwnershipLedger) CreatePartition(partition, broker string) (PartitionView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if partition == "" || broker == "" {
		return PartitionView{}, l.recordRejectionLocked(ErrArgument)
	}
	if _, exists := l.partitions[partition]; exists {
		return PartitionView{}, l.recordRejectionLocked(ErrPartitionExists)
	}
	owner, ok := l.brokers[broker]
	if !ok {
		return PartitionView{}, l.recordRejectionLocked(ErrBrokerNotFound)
	}
	if len(l.partitions) >= l.cfg.MaxPartitions {
		return PartitionView{}, l.recordRejectionLocked(ErrPartitionLimit)
	}

	l.advanceRevisionLocked()
	row := &partitionRow{partition: partition, owner: broker, epoch: 1, revision: l.revision}
	l.partitions[partition] = row
	owner.partitions[partition] = struct{}{}
	owner.revision = l.revision
	l.stats.Created++
	l.syncCountsLocked()
	return partitionView(row), nil
}

// Partition reports one partition.
func (l *PartitionOwnershipLedger) Partition(partition string) (PartitionView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.partitions[partition]
	if !ok {
		return PartitionView{}, false
	}
	return partitionView(row), true
}

// Partitions lists every partition in ascending order.
func (l *PartitionOwnershipLedger) Partitions() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return sortedStringKeys(l.partitions)
}

// PartitionCount reports how many partitions exist.
func (l *PartitionOwnershipLedger) PartitionCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.partitions)
}

// BrokerPartitions lists, in ascending partition order, the partitions one
// broker currently owns.
func (l *PartitionOwnershipLedger) BrokerPartitions(broker string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.brokers[broker]
	if !ok {
		return []string{}
	}
	return sortedSet(row.partitions)
}

// Assignments lists every partition with its owner and ownership epoch in
// ascending partition order.
func (l *PartitionOwnershipLedger) Assignments() []OwnershipView {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]OwnershipView, 0, len(l.partitions))
	for _, row := range l.partitions {
		out = append(out, ownershipView(row))
	}
	slices.SortFunc(out, func(a, b OwnershipView) int {
		return compareStrings(a.Partition, b.Partition)
	})
	return out
}

// Ownership reports one partition's owner and ownership epoch as a pair.
func (l *PartitionOwnershipLedger) Ownership(partition string) (OwnershipView, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.partitions[partition]
	if !ok {
		return OwnershipView{}, false
	}
	return ownershipView(row), true
}

// Append accepts one write for one partition. The writing broker must be the
// current owner, the epoch must equal the current ownership epoch of the
// partition, and the partition must not be sealed at that epoch.
func (l *PartitionOwnershipLedger) Append(partition, broker string, epoch uint64) (AppendReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if partition == "" || broker == "" {
		return AppendReceipt{}, l.recordRejectionLocked(ErrArgument)
	}
	row, ok := l.partitions[partition]
	if !ok {
		return AppendReceipt{}, l.recordRejectionLocked(ErrPartitionMiss)
	}
	if _, ok := l.brokers[broker]; !ok {
		return AppendReceipt{}, l.recordRejectionLocked(ErrBrokerNotFound)
	}

	if row.sealed && epoch == row.sealedEpoch {
		return AppendReceipt{}, l.recordRejectionLocked(ErrSealed)
	}
	if epoch != row.epoch || broker != row.owner {
		return AppendReceipt{}, l.recordRejectionLocked(fmt.Errorf("%w: owner/epoch pair does not match current ownership", ErrStaleEpoch))
	}
	if row.sealed {
		return AppendReceipt{}, l.recordRejectionLocked(ErrSealed)
	}

	row.offset++
	l.advanceRevisionLocked()
	row.revision = l.revision
	l.stats.Appended++
	l.stats.Offset++
	l.syncCountsLocked()

	receipt := AppendReceipt{
		Partition: partition,
		Broker:    broker,
		Epoch:     epoch,
		Offset:    row.offset,
		Scanned:   2,
		Revision:  l.revision,
	}
	l.lastAppend = receipt
	return receipt, nil
}

// Seal seals one partition at its current ownership epoch. A sealed partition
// accepts no further append at that epoch; the next ownership epoch starts
// unsealed.
func (l *PartitionOwnershipLedger) Seal(partition string, epoch uint64) (SealReceipt, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if partition == "" {
		return SealReceipt{}, l.recordRejectionLocked(ErrArgument)
	}
	row, ok := l.partitions[partition]
	if !ok {
		return SealReceipt{}, l.recordRejectionLocked(ErrPartitionMiss)
	}
	if epoch != row.epoch {
		return SealReceipt{}, l.recordRejectionLocked(ErrStaleEpoch)
	}
	if row.sealed && row.sealedEpoch == row.epoch {
		return SealReceipt{}, l.recordRejectionLocked(ErrSealed)
	}

	row.sealed = true
	row.sealedEpoch = epoch
	l.sealedCount++
	l.advanceRevisionLocked()
	row.revision = l.revision
	l.stats.Seals++
	l.syncCountsLocked()

	receipt := SealReceipt{
		Partition: partition,
		Epoch:     epoch,
		Watermark: row.offset,
		Sealed:    1,
		Scanned:   1,
		Revision:  l.revision,
	}
	l.lastSeal = receipt
	return receipt, nil
}

func (l *PartitionOwnershipLedger) beginHandoverLocked(partition, to string, epoch uint64) (HandoverPlan, error) {
	if partition == "" || to == "" {
		return HandoverPlan{}, ErrArgument
	}
	row, ok := l.partitions[partition]
	if !ok {
		return HandoverPlan{}, ErrPartitionMiss
	}
	if _, ok := l.brokers[to]; !ok {
		return HandoverPlan{}, ErrBrokerNotFound
	}
	if to == row.owner {
		return HandoverPlan{}, ErrSameBroker
	}
	if epoch != row.epoch {
		return HandoverPlan{}, ErrStaleEpoch
	}
	if len(l.plans) >= l.cfg.MaxHandovers {
		return HandoverPlan{}, ErrHandoverLimit
	}

	id := l.nextPlan
	l.nextPlan++
	plan := &handoverRow{
		id:        id,
		partition: partition,
		from:      row.owner,
		to:        to,
		epoch:     epoch,
		revision:  l.revision,
	}
	l.plans[id] = plan
	l.syncCountsLocked()
	return planView(plan), nil
}

// BeginHandover prepares one ownership handover. The target broker must be
// registered, must not already be the owner, and the given epoch must equal the
// current ownership epoch of the partition. Preparing a handover does not
// change the revision or the ownership pair.
func (l *PartitionOwnershipLedger) BeginHandover(partition, to string, epoch uint64) (HandoverPlan, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	plan, err := l.beginHandoverLocked(partition, to, epoch)
	if err != nil {
		return HandoverPlan{}, l.recordRejectionLocked(err)
	}
	return plan, nil
}

func (l *PartitionOwnershipLedger) commitHandoverLocked(id uint64, epoch uint64) (HandoverReport, error) {
	plan, ok := l.plans[id]
	if !ok {
		return HandoverReport{}, ErrPlanNotFound
	}
	row, ok := l.partitions[plan.partition]
	if !ok {
		return HandoverReport{}, fmt.Errorf("%w: plan references a missing partition", ErrInvariant)
	}
	source, ok := l.brokers[plan.from]
	if !ok {
		return HandoverReport{}, fmt.Errorf("%w: plan source broker is missing", ErrInvariant)
	}
	target, ok := l.brokers[plan.to]
	if !ok {
		return HandoverReport{}, ErrBrokerNotFound
	}

	if plan.revision != l.revision {
		return HandoverReport{}, fmt.Errorf("%w: plan revision %d is no longer current revision %d", ErrStaleEpoch, plan.revision, l.revision)
	}
	if epoch != plan.epoch || epoch != row.epoch || plan.epoch != row.epoch {
		return HandoverReport{}, fmt.Errorf("%w: commit epoch does not match the planned ownership generation", ErrStaleEpoch)
	}
	if row.owner != plan.from {
		return HandoverReport{}, fmt.Errorf("%w: plan source does not match current owner", ErrInvariant)
	}
	if row.owner == plan.to {
		return HandoverReport{}, ErrSameBroker
	}

	delete(source.partitions, row.partition)
	target.partitions[row.partition] = struct{}{}

	wasSealed := row.sealed
	row.owner = plan.to
	row.epoch++
	row.sealed = false
	row.sealedEpoch = 0
	if wasSealed {
		l.sealedCount--
	}

	l.advanceRevisionLocked()
	row.revision = l.revision
	source.revision = l.revision
	target.revision = l.revision
	delete(l.plans, id)
	l.stats.Handovers++
	l.syncCountsLocked()

	report := HandoverReport{
		ID:        id,
		Partition: row.partition,
		From:      plan.from,
		To:        plan.to,
		Epoch:     row.epoch,
		Moved:     1,
		Scanned:   4,
		Revision:  l.revision,
	}
	l.lastMove = report
	return report, nil
}

// CommitHandover applies one prepared handover. The plan, the given epoch and
// the partition must all still belong to the revision at which the plan was
// prepared; the target must still be registered. On success the owner changes,
// the ownership epoch advances by one, and the seal of the previous epoch is
// cleared.
func (l *PartitionOwnershipLedger) CommitHandover(id uint64, epoch uint64) (HandoverReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	report, err := l.commitHandoverLocked(id, epoch)
	if err != nil {
		return HandoverReport{}, l.recordRejectionLocked(err)
	}
	return report, nil
}

// AbortHandover drops one open plan without touching any partition.
func (l *PartitionOwnershipLedger) AbortHandover(id uint64) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.plans[id]; !ok {
		return l.recordRejectionLocked(ErrPlanNotFound)
	}
	delete(l.plans, id)
	l.syncCountsLocked()
	return nil
}

// Handover prepares and commits one ownership handover in a single call.
func (l *PartitionOwnershipLedger) Handover(partition, to string, epoch uint64) (HandoverReport, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	plan, err := l.beginHandoverLocked(partition, to, epoch)
	if err != nil {
		return HandoverReport{}, l.recordRejectionLocked(err)
	}
	report, err := l.commitHandoverLocked(plan.ID, epoch)
	if err != nil {
		return HandoverReport{}, l.recordRejectionLocked(err)
	}
	return report, nil
}

// Plan reports one open handover plan.
func (l *PartitionOwnershipLedger) Plan(id uint64) (HandoverPlan, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row, ok := l.plans[id]
	if !ok {
		return HandoverPlan{}, false
	}
	return planView(row), true
}

// Plans lists every open handover plan in ascending plan number order.
func (l *PartitionOwnershipLedger) Plans() []HandoverPlan {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]HandoverPlan, 0, len(l.plans))
	for _, row := range l.plans {
		out = append(out, planView(row))
	}
	slices.SortFunc(out, func(a, b HandoverPlan) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return out
}

// PlanCount reports how many handover plans are open.
func (l *PartitionOwnershipLedger) PlanCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.plans)
}

func (l *PartitionOwnershipLedger) toSnapshotPayloadLocked() snapshotPayload {
	l.syncCountsLocked()
	payload := snapshotPayload{
		Kind:         snapshotKind,
		Version:      snapshotVersion,
		Config:       l.cfg,
		Revision:     l.revision,
		NextPlan:     l.nextPlan,
		Stats:        l.stats,
		LastAppend:   l.lastAppend,
		LastHandover: l.lastMove,
		LastSeal:     l.lastSeal,
	}

	for _, row := range l.brokers {
		payload.Brokers = append(payload.Brokers, brokerSnapshot{
			Broker:     row.broker,
			Partitions: sortedSet(row.partitions),
			Revision:   row.revision,
		})
	}
	slices.SortFunc(payload.Brokers, func(a, b brokerSnapshot) int { return compareStrings(a.Broker, b.Broker) })

	for _, row := range l.partitions {
		payload.Partitions = append(payload.Partitions, partitionSnapshot{
			Partition:   row.partition,
			Owner:       row.owner,
			Epoch:       row.epoch,
			Offset:      row.offset,
			Sealed:      row.sealed,
			SealedEpoch: row.sealedEpoch,
			Revision:    row.revision,
		})
	}
	slices.SortFunc(payload.Partitions, func(a, b partitionSnapshot) int {
		return compareStrings(a.Partition, b.Partition)
	})

	for _, row := range l.plans {
		payload.Plans = append(payload.Plans, planSnapshot{
			ID:        row.id,
			Partition: row.partition,
			From:      row.from,
			To:        row.to,
			Epoch:     row.epoch,
			Revision:  row.revision,
		})
	}
	slices.SortFunc(payload.Plans, func(a, b planSnapshot) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return payload
}

// Snapshot exports the ledger as opaque bytes.
func (l *PartitionOwnershipLedger) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	data, err := json.Marshal(l.toSnapshotPayloadLocked())
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	return data, nil
}

func loadSnapshot(data []byte) (*PartitionOwnershipLedger, error) {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	if payload.Kind != snapshotKind || payload.Version != snapshotVersion {
		return nil, errors.New("unsupported snapshot format")
	}
	if !validConfig(payload.Config) {
		return nil, ErrConfig
	}

	candidate := NewPartitionOwnershipLedger(payload.Config)
	candidate.revision = payload.Revision
	candidate.nextPlan = payload.NextPlan
	candidate.stats = payload.Stats
	candidate.lastAppend = payload.LastAppend
	candidate.lastMove = payload.LastHandover
	candidate.lastSeal = payload.LastSeal

	for _, item := range payload.Brokers {
		if item.Broker == "" {
			return nil, ErrArgument
		}
		if _, exists := candidate.brokers[item.Broker]; exists {
			return nil, ErrBrokerExists
		}
		row := &brokerRow{broker: item.Broker, partitions: make(map[string]struct{}), revision: item.Revision}
		for _, partition := range item.Partitions {
			if partition == "" {
				return nil, ErrArgument
			}
			if _, exists := row.partitions[partition]; exists {
				return nil, ErrPartitionExists
			}
			row.partitions[partition] = struct{}{}
		}
		candidate.brokers[item.Broker] = row
	}

	for _, item := range payload.Partitions {
		if item.Partition == "" {
			return nil, ErrArgument
		}
		if _, exists := candidate.partitions[item.Partition]; exists {
			return nil, ErrPartitionExists
		}
		candidate.partitions[item.Partition] = &partitionRow{
			partition:   item.Partition,
			owner:       item.Owner,
			epoch:       item.Epoch,
			offset:      item.Offset,
			sealed:      item.Sealed,
			sealedEpoch: item.SealedEpoch,
			revision:    item.Revision,
		}
	}

	for _, item := range payload.Plans {
		if item.ID == 0 {
			return nil, ErrPlanNotFound
		}
		if _, exists := candidate.plans[item.ID]; exists {
			return nil, ErrPlanNotFound
		}
		candidate.plans[item.ID] = &handoverRow{
			id:        item.ID,
			partition: item.Partition,
			from:      item.From,
			to:        item.To,
			epoch:     item.Epoch,
			revision:  item.Revision,
		}
	}

	for _, row := range candidate.partitions {
		if row.sealed {
			candidate.sealedCount++
		}
	}
	if err := candidate.validateLocked(); err != nil {
		return nil, err
	}

	candidate.syncCountsLocked()
	candidate.stats.Restores++
	return candidate, nil
}

// Restore replaces the whole ledger with one exported earlier. The bounds,
// revision, broker index, partition table, ownership pairs, offsets, seals,
// open plans and counters of the snapshot are restored together; a malformed
// payload is rejected atomically.
func (l *PartitionOwnershipLedger) Restore(data []byte) error {
	candidate, err := loadSnapshot(data)
	if err != nil {
		l.mu.Lock()
		l.stats.Rejected++
		l.mu.Unlock()
		return fmt.Errorf("%w: %v", ErrSnapshot, err)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.cfg = candidate.cfg
	l.revision = candidate.revision
	l.nextPlan = candidate.nextPlan
	l.sealedCount = candidate.sealedCount
	l.brokers = candidate.brokers
	l.partitions = candidate.partitions
	l.plans = candidate.plans
	l.stats = candidate.stats
	l.lastAppend = candidate.lastAppend
	l.lastMove = candidate.lastMove
	l.lastSeal = candidate.lastSeal
	return nil
}

// Validate checks the internal consistency of the ledger.
func (l *PartitionOwnershipLedger) Validate() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.validateLocked()
}

func (l *PartitionOwnershipLedger) validateLocked() error {
	if !validConfig(l.cfg) {
		return fmt.Errorf("%w: configuration bounds must be positive", ErrInvariant)
	}
	if l.nextPlan == 0 {
		return fmt.Errorf("%w: next plan identifier is zero", ErrInvariant)
	}
	if l.stats.Brokers != len(l.brokers) || l.stats.Partitions != len(l.partitions) || l.stats.OpenPlans != len(l.plans) {
		return fmt.Errorf("%w: cached counts do not match indexes", ErrInvariant)
	}

	for id, row := range l.brokers {
		if row == nil || id == "" || row.broker != id || row.partitions == nil {
			return fmt.Errorf("%w: invalid broker row %q", ErrInvariant, id)
		}
		if row.revision > l.revision {
			return fmt.Errorf("%w: broker revision %d is ahead of ledger revision %d", ErrInvariant, row.revision, l.revision)
		}
		for partitionID := range row.partitions {
			partition := l.partitions[partitionID]
			if partition == nil || partition.partition != partitionID || partition.owner != id {
				return fmt.Errorf("%w: broker %q index contains mismatched partition %q", ErrInvariant, id, partitionID)
			}
		}
	}

	var epochAdvances int64
	sealedCount := 0
	for id, row := range l.partitions {
		if row == nil || id == "" || row.partition != id {
			return fmt.Errorf("%w: invalid partition row %q", ErrInvariant, id)
		}
		if row.owner == "" {
			return fmt.Errorf("%w: partition %q has no owner", ErrInvariant, id)
		}
		owner, ok := l.brokers[row.owner]
		if !ok {
			return fmt.Errorf("%w: partition %q owner %q is unknown", ErrInvariant, id, row.owner)
		}
		if _, indexed := owner.partitions[id]; !indexed {
			return fmt.Errorf("%w: partition %q is missing from owner index", ErrInvariant, id)
		}
		if row.epoch == 0 {
			return fmt.Errorf("%w: partition %q has zero epoch", ErrInvariant, id)
		}
		if row.revision > l.revision {
			return fmt.Errorf("%w: partition revision %d is ahead of ledger revision %d", ErrInvariant, row.revision, l.revision)
		}
		if row.sealed {
			sealedCount++
			if row.sealedEpoch != row.epoch {
				return fmt.Errorf("%w: partition %q sealed epoch does not match current epoch", ErrInvariant, id)
			}
		} else if row.sealedEpoch != 0 {
			return fmt.Errorf("%w: partition %q has a sealed epoch without a seal", ErrInvariant, id)
		}
		epochAdvances += int64(row.epoch - 1)
	}
	if sealedCount != l.sealedCount {
		return fmt.Errorf("%w: sealed count %d does not match rows %d", ErrInvariant, l.sealedCount, sealedCount)
	}

	var maxPlanID uint64
	for id, row := range l.plans {
		if row == nil || id == 0 || row.id != id {
			return fmt.Errorf("%w: invalid plan row %d", ErrInvariant, id)
		}
		if id >= l.nextPlan {
			return fmt.Errorf("%w: plan %d exceeds next plan identifier %d", ErrInvariant, id, l.nextPlan)
		}
		if id > maxPlanID {
			maxPlanID = id
		}
		partition := l.partitions[row.partition]
		if partition == nil {
			return fmt.Errorf("%w: plan %d references missing partition", ErrInvariant, id)
		}
		if _, ok := l.brokers[row.from]; !ok {
			return fmt.Errorf("%w: plan %d references missing source broker", ErrInvariant, id)
		}
		target, ok := l.brokers[row.to]
		if !ok {
			return fmt.Errorf("%w: plan %d references missing target broker", ErrInvariant, id)
		}
		if row.from != partition.owner || row.epoch != partition.epoch || row.to == row.from {
			return fmt.Errorf("%w: plan %d ownership pair is inconsistent", ErrInvariant, id)
		}
		if _, owned := target.partitions[partition.partition]; owned && partition.owner == row.to {
			return fmt.Errorf("%w: plan %d targets an already owned partition", ErrInvariant, id)
		}
		if row.revision > l.revision {
			return fmt.Errorf("%w: plan revision is ahead of ledger revision", ErrInvariant)
		}
	}
	if len(l.plans) > 0 && l.nextPlan <= maxPlanID {
		return fmt.Errorf("%w: next plan identifier did not advance", ErrInvariant)
	}

	if l.stats.Registered != int64(len(l.brokers)) {
		return fmt.Errorf("%w: registered counter does not match broker count", ErrInvariant)
	}
	if l.stats.Created != int64(len(l.partitions)) {
		return fmt.Errorf("%w: created counter does not match partition count", ErrInvariant)
	}
	if uint64(l.stats.Appended) != l.stats.Offset {
		return fmt.Errorf("%w: append counter and offset aggregate differ", ErrInvariant)
	}
	if l.stats.Handovers != epochAdvances {
		return fmt.Errorf("%w: handover counter does not match epoch advances", ErrInvariant)
	}
	expectedRevision := uint64(l.stats.Registered) + uint64(l.stats.Created) + uint64(l.stats.Appended) +
		uint64(l.stats.Seals) + uint64(l.stats.Handovers)
	if l.revision != expectedRevision {
		return fmt.Errorf("%w: revision %d does not match activity revision %d", ErrInvariant, l.revision, expectedRevision)
	}
	return nil
}

// Summary reports the shape of the ledger.
func (l *PartitionOwnershipLedger) Summary() Summary {
	l.mu.Lock()
	defer l.mu.Unlock()
	return Summary{
		Brokers:    len(l.brokers),
		Partitions: len(l.partitions),
		OpenPlans:  len(l.plans),
		Sealed:     l.sealedCount,
		Offset:     l.stats.Offset,
		Revision:   l.revision,
	}
}

// Stats reports the counters of the ledger.
func (l *PartitionOwnershipLedger) Stats() Stats {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.syncCountsLocked()
	return l.stats
}

// LastAppend reports the most recent accepted append.
func (l *PartitionOwnershipLedger) LastAppend() AppendReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastAppend
}

// LastHandover reports the most recent accepted handover.
func (l *PartitionOwnershipLedger) LastHandover() HandoverReport {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastMove
}

// LastSeal reports the most recent accepted seal.
func (l *PartitionOwnershipLedger) LastSeal() SealReceipt {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lastSeal
}

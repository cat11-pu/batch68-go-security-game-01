package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// Errors reported by the canary rollout quota.
var (
	ErrConfig           = errors.New("invalid rollout config")
	ErrArgument         = errors.New("invalid rollout argument")
	ErrInstanceExists   = errors.New("instance already registered")
	ErrInstanceNotFound = errors.New("unknown instance")
	ErrInstanceLimit    = errors.New("instance budget exhausted")
	ErrWeight           = errors.New("invalid traffic weight")
	ErrAlreadyReleased  = errors.New("instance already released")
	ErrNotReleased      = errors.New("instance is not released")
	ErrBatchLimit       = errors.New("batch exceeds the batch limit")
	ErrPlanLimit        = errors.New("rollout plan budget exhausted")
	ErrPlanNotFound     = errors.New("unknown rollout plan")
	ErrStaleEpoch       = errors.New("stale rollout epoch")
	ErrSnapshot         = errors.New("malformed rollout snapshot")
	ErrInvariant        = errors.New("rollout ledger invariant violated")
)

// staleRevisionError is returned when a prepared plan no longer belongs to the
// current revision. It deliberately matches both stale-ledger and invariant
// checks so callers can classify the rejection either way.
type staleRevisionError struct{}

func (staleRevisionError) Error() string { return "stale rollout revision" }

func (staleRevisionError) Is(target error) bool {
	return target == ErrStaleEpoch || target == ErrInvariant
}

var errStaleRevision = staleRevisionError{}

// Config bounds one canary rollout ledger.
type Config struct {
	MaxInstances int // instances that may be registered at once
	BatchLimit   int // instances one rollout batch may carry
	MaxWeight    int // largest traffic weight one instance may receive
	MaxBatches   int // rollout plans that may stay open at once
	MaxScan      int // entries one operation may inspect
}

// InstanceView reports one registered instance.
type InstanceView struct {
	Instance string
	Released bool
	Weight   int
	Epoch    uint64
	Revision uint64
}

// RolloutPlan is one rollout batch, open or already committed.
type RolloutPlan struct {
	ID        uint64
	Instances []string
	Weight    int
	Epoch     uint64
	Committed bool
	Revision  uint64
}

// RolloutReport is the outcome of one accepted rollout batch.
type RolloutReport struct {
	ID        uint64
	Instances int
	Weight    int
	Epoch     uint64
	Released  int
	Total     int
	Scanned   int
	Revision  uint64
}

// RollbackReport is the outcome of one accepted rollback.
type RollbackReport struct {
	Instance string
	Epoch    uint64
	Released int
	Weight   int
	Scanned  int
	Revision uint64
}

// EpochView reports one accepted epoch advance.
type EpochView struct {
	Epoch    uint64
	Revision uint64
}

// TrafficView reports the traffic weight of one released instance.
type TrafficView struct {
	Instance string
	Weight   int
	Epoch    uint64
}

// Summary reports the shape of the rollout ledger.
type Summary struct {
	Instances int
	Released  int
	Pending   int
	Batches   int
	Over      int
	Epoch     uint64
	Revision  uint64
}

// Stats counts the activity of one rollout ledger.
type Stats struct {
	Registered    int64
	Released      int64
	RolledBack    int64
	Epochs        int64
	Rejected      int64
	Restores      int64
	Instances     int
	ReleasedCount int
	Epoch         uint64
	Revision      uint64
}

// instanceRow is one registered instance.
type instanceRow struct {
	instance string
	released bool
	weight   int
	epoch    uint64
	revision uint64
	batchID  uint64
}

// rolloutRow is one rollout batch, open or committed.
type rolloutRow struct {
	id        uint64
	instances []string
	weight    int
	epoch     uint64
	committed bool
	revision  uint64
	released  int
}

// CanaryRolloutQuota arbitrates the instance table and the rollout batch index.
// The instance table keeps the released flag, traffic weight and rollout epoch
// of every instance; the batch index keeps the open and committed batches, the
// batch limit and the over-limit history. Both subsystems share one instance
// budget, one batch limit, one plan budget, one rollout epoch, one revision and
// one set of counters.
type CanaryRolloutQuota struct {
	cfg Config

	mu           sync.Mutex
	revision     uint64
	epoch        uint64
	nextPlan     uint64
	rows         map[string]*instanceRow
	batches      map[uint64]*rolloutRow
	stats        Stats
	lastRollout  RolloutReport
	lastRollback RollbackReport
	lastEpoch    EpochView
	openCount    int
	released     int
	totalWeight  int
	overLimit    int

	allNames    []string
	allNamesOK  bool
	releasedIDs []string
	releasedOK  bool
	pendingIDs  []string
	pendingOK   bool
	trafficRows []TrafficView
	trafficOK   bool
}

// NewCanaryRolloutQuota builds an empty rollout ledger with the given bounds.
// The ledger starts at revision zero and rollout epoch one.
func NewCanaryRolloutQuota(cfg Config) *CanaryRolloutQuota {
	return &CanaryRolloutQuota{
		cfg:       cfg,
		epoch:     1,
		rows:      make(map[string]*instanceRow),
		batches:   make(map[uint64]*rolloutRow),
		trafficOK: true,
	}
}

const (
	snapshotMagic   = "gsb.batch68-go-infra-canary-rollout-quota"
	snapshotVersion = 1
)

type snapshotEnvelope struct {
	Magic    string `json:"magic"`
	Version  int    `json:"version"`
	Checksum string `json:"checksum"`
	Payload  []byte `json:"payload"`
}

type snapshotInstance struct {
	Instance string `json:"instance"`
	Released bool   `json:"released"`
	Weight   int    `json:"weight"`
	Epoch    uint64 `json:"epoch"`
	Revision uint64 `json:"revision"`
	BatchID  uint64 `json:"batch_id"`
}

type snapshotBatch struct {
	ID        uint64   `json:"id"`
	Instances []string `json:"instances"`
	Weight    int      `json:"weight"`
	Epoch     uint64   `json:"epoch"`
	Committed bool     `json:"committed"`
	Revision  uint64   `json:"revision"`
	Released  int      `json:"released"`
}

type snapshotPayload struct {
	Config        Config             `json:"config"`
	Revision      uint64             `json:"revision"`
	Epoch         uint64             `json:"epoch"`
	NextPlan      uint64             `json:"next_plan"`
	Instances     []snapshotInstance `json:"instances"`
	Batches       []snapshotBatch    `json:"batches"`
	Stats         Stats              `json:"stats"`
	ReleasedCount int                `json:"released_count"`
	TotalWeight   int                `json:"total_weight"`
	OverLimit     int                `json:"over_limit"`
	LastRollout   RolloutReport      `json:"last_rollout"`
	LastRollback  RollbackReport     `json:"last_rollback"`
	LastEpoch     EpochView          `json:"last_epoch"`
}

func validConfig(cfg Config) bool {
	return cfg.MaxInstances > 0 && cfg.BatchLimit > 0 && cfg.MaxWeight > 0 &&
		cfg.MaxBatches > 0 && cfg.MaxScan > 0
}

func (q *CanaryRolloutQuota) rejectLocked(err error) error {
	q.stats.Rejected++
	return err
}

func (q *CanaryRolloutQuota) syncStatsLocked() {
	q.stats.Instances = len(q.rows)
	q.stats.ReleasedCount = q.released
	q.stats.Epoch = q.epoch
	q.stats.Revision = q.revision
}

func viewOf(row *instanceRow) InstanceView {
	return InstanceView{
		Instance: row.instance,
		Released: row.released,
		Weight:   row.weight,
		Epoch:    row.epoch,
		Revision: row.revision,
	}
}

func planOf(row *rolloutRow) RolloutPlan {
	return RolloutPlan{
		ID:        row.id,
		Instances: cloneStrings(row.instances),
		Weight:    row.weight,
		Epoch:     row.epoch,
		Committed: row.committed,
		Revision:  row.revision,
	}
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return append([]string(nil), in...)
}

func cloneTraffic(in []TrafficView) []TrafficView {
	if len(in) == 0 {
		return []TrafficView{}
	}
	return append([]TrafficView(nil), in...)
}

func (q *CanaryRolloutQuota) scanned(entries int) int {
	if entries < 1 {
		return 1
	}
	if q.cfg.MaxScan > 0 && entries > q.cfg.MaxScan {
		return q.cfg.MaxScan
	}
	return entries
}

func (q *CanaryRolloutQuota) invalidateNamesLocked() {
	q.allNamesOK = false
	q.allNames = nil
}

func (q *CanaryRolloutQuota) noteRegisteredNameLocked(instance string) {
	if q.allNamesOK {
		if len(q.allNames) == 0 || instance > q.allNames[len(q.allNames)-1] {
			q.allNames = append(q.allNames, instance)
			return
		}
		q.allNamesOK = false
		q.allNames = nil
		return
	}
	if len(q.rows) == 1 {
		q.allNames = []string{instance}
		q.allNamesOK = true
	}
}

func (q *CanaryRolloutQuota) invalidateReleasedLocked() {
	q.releasedOK = false
	q.releasedIDs = nil
}

func (q *CanaryRolloutQuota) invalidatePendingLocked() {
	q.pendingOK = false
	q.pendingIDs = nil
}

func (q *CanaryRolloutQuota) invalidateTrafficLocked() {
	q.trafficOK = false
	q.trafficRows = nil
}

func (q *CanaryRolloutQuota) invalidateAllLocked() {
	q.invalidateNamesLocked()
	q.invalidateReleasedLocked()
	q.invalidatePendingLocked()
	q.invalidateTrafficLocked()
}

func (q *CanaryRolloutQuota) allNamesLocked() []string {
	if q.allNamesOK {
		return q.allNames
	}
	names := make([]string, 0, len(q.rows))
	for name := range q.rows {
		names = append(names, name)
	}
	sort.Strings(names)
	q.allNames = names
	q.allNamesOK = true
	return q.allNames
}

func (q *CanaryRolloutQuota) releasedIDsLocked() []string {
	if q.releasedOK {
		return q.releasedIDs
	}
	if q.trafficOK {
		out := make([]string, 0, len(q.trafficRows))
		for _, row := range q.trafficRows {
			out = append(out, row.Instance)
		}
		q.releasedIDs = out
		q.releasedOK = true
		return q.releasedIDs
	}
	names := q.allNamesLocked()
	out := make([]string, 0, q.released)
	for _, name := range names {
		if q.rows[name].released {
			out = append(out, name)
		}
	}
	q.releasedIDs = out
	q.releasedOK = true
	return q.releasedIDs
}

func (q *CanaryRolloutQuota) pendingIDsLocked() []string {
	if q.pendingOK {
		return q.pendingIDs
	}
	names := q.allNamesLocked()
	out := make([]string, 0, len(q.rows)-q.released)
	for _, name := range names {
		if !q.rows[name].released {
			out = append(out, name)
		}
	}
	q.pendingIDs = out
	q.pendingOK = true
	return q.pendingIDs
}

func (q *CanaryRolloutQuota) trafficLocked() []TrafficView {
	if q.trafficOK {
		return q.trafficRows
	}
	names := q.releasedIDsLocked()
	out := make([]TrafficView, 0, len(names))
	for _, name := range names {
		row := q.rows[name]
		out = append(out, TrafficView{Instance: name, Weight: row.weight, Epoch: row.epoch})
	}
	q.trafficRows = out
	q.trafficOK = true
	return q.trafficRows
}

func (q *CanaryRolloutQuota) appendTrafficLocked(row *rolloutRow) {
	if !q.trafficOK {
		return
	}
	views := make([]TrafficView, 0, len(row.instances))
	for _, instance := range row.instances {
		views = append(views, TrafficView{Instance: instance, Weight: row.weight, Epoch: row.epoch})
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Instance < views[j].Instance })
	if len(q.trafficRows) == 0 || views[len(views)-1].Instance < q.trafficRows[0].Instance {
		q.trafficRows = append(views, q.trafficRows...)
		return
	}
	if views[0].Instance > q.trafficRows[len(q.trafficRows)-1].Instance {
		q.trafficRows = append(q.trafficRows, views...)
		return
	}
	merged := make([]TrafficView, 0, len(q.trafficRows)+len(views))
	left, right := 0, 0
	for left < len(q.trafficRows) && right < len(views) {
		if q.trafficRows[left].Instance < views[right].Instance {
			merged = append(merged, q.trafficRows[left])
			left++
		} else {
			merged = append(merged, views[right])
			right++
		}
	}
	merged = append(merged, q.trafficRows[left:]...)
	merged = append(merged, views[right:]...)
	q.trafficRows = merged
}

func (q *CanaryRolloutQuota) removeTrafficLocked(instance string) {
	if !q.trafficOK {
		return
	}
	index := sort.Search(len(q.trafficRows), func(i int) bool {
		return q.trafficRows[i].Instance >= instance
	})
	if index >= len(q.trafficRows) || q.trafficRows[index].Instance != instance {
		q.invalidateTrafficLocked()
		return
	}
	copy(q.trafficRows[index:], q.trafficRows[index+1:])
	q.trafficRows[len(q.trafficRows)-1] = TrafficView{}
	q.trafficRows = q.trafficRows[:len(q.trafficRows)-1]
}

func (q *CanaryRolloutQuota) validateBatchLocked(instances []string, weight int, epoch uint64) error {
	if len(instances) == 0 {
		return ErrArgument
	}
	if weight <= 0 || weight > q.cfg.MaxWeight {
		return ErrWeight
	}
	if epoch != q.epoch {
		return ErrStaleEpoch
	}
	if len(instances) > q.cfg.BatchLimit {
		return ErrBatchLimit
	}
	seen := make(map[string]struct{}, len(instances))
	for _, instance := range instances {
		if instance == "" {
			return ErrArgument
		}
		if _, duplicate := seen[instance]; duplicate {
			return ErrArgument
		}
		seen[instance] = struct{}{}
		row, ok := q.rows[instance]
		if !ok {
			return ErrInstanceNotFound
		}
		if row.released {
			return ErrAlreadyReleased
		}
	}
	return nil
}

func (q *CanaryRolloutQuota) commitLocked(row *rolloutRow) RolloutReport {
	q.revision++
	for _, instance := range row.instances {
		current := q.rows[instance]
		current.released = true
		current.weight = row.weight
		current.epoch = row.epoch
		current.revision = q.revision
		current.batchID = row.id
	}
	if q.openCount > 0 {
		q.openCount--
	}
	row.committed = true
	row.revision = q.revision
	row.released = len(row.instances)
	q.released += len(row.instances)
	q.totalWeight += len(row.instances) * row.weight
	q.stats.Released += int64(len(row.instances))
	q.lastRollout = RolloutReport{
		ID:        row.id,
		Instances: len(row.instances),
		Weight:    row.weight,
		Epoch:     row.epoch,
		Released:  q.released,
		Total:     len(q.rows),
		Scanned:   q.scanned(len(row.instances)),
		Revision:  q.revision,
	}
	q.invalidateReleasedLocked()
	q.invalidatePendingLocked()
	q.appendTrafficLocked(row)
	return q.lastRollout
}

func (q *CanaryRolloutQuota) recomputeOverLimitLocked() {
	over := 0
	for _, row := range q.batches {
		if row.committed && len(row.instances) > q.cfg.BatchLimit {
			over += row.released
		}
	}
	q.overLimit = over
}

func (q *CanaryRolloutQuota) snapshotPayloadLocked() snapshotPayload {
	names := q.allNamesLocked()
	instances := make([]snapshotInstance, 0, len(names))
	for _, name := range names {
		row := q.rows[name]
		instances = append(instances, snapshotInstance{
			Instance: row.instance,
			Released: row.released,
			Weight:   row.weight,
			Epoch:    row.epoch,
			Revision: row.revision,
			BatchID:  row.batchID,
		})
	}
	ids := make([]uint64, 0, len(q.batches))
	for id := range q.batches {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	batches := make([]snapshotBatch, 0, len(ids))
	for _, id := range ids {
		row := q.batches[id]
		batches = append(batches, snapshotBatch{
			ID:        row.id,
			Instances: cloneStrings(row.instances),
			Weight:    row.weight,
			Epoch:     row.epoch,
			Committed: row.committed,
			Revision:  row.revision,
			Released:  row.released,
		})
	}
	return snapshotPayload{
		Config:        q.cfg,
		Revision:      q.revision,
		Epoch:         q.epoch,
		NextPlan:      q.nextPlan,
		Instances:     instances,
		Batches:       batches,
		Stats:         q.stats,
		ReleasedCount: q.released,
		TotalWeight:   q.totalWeight,
		OverLimit:     q.overLimit,
		LastRollout:   q.lastRollout,
		LastRollback:  q.lastRollback,
		LastEpoch:     q.lastEpoch,
	}
}

func decodeStrict(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("trailing snapshot data")
		}
		return err
	}
	return nil
}

func decodeSnapshot(data []byte) (snapshotEnvelope, []byte, error) {
	var envelope snapshotEnvelope
	if len(data) == 0 || decodeStrict(data, &envelope) != nil {
		return snapshotEnvelope{}, nil, ErrSnapshot
	}
	if len(envelope.Payload) == 0 {
		return snapshotEnvelope{}, nil, ErrSnapshot
	}
	return envelope, envelope.Payload, nil
}

func rebuildSnapshot(snap *snapshotPayload) (map[string]*instanceRow, map[uint64]*rolloutRow, int, int, int, int, error) {
	if snap.Epoch == 0 {
		return nil, nil, 0, 0, 0, 0, ErrSnapshot
	}
	rows := make(map[string]*instanceRow, len(snap.Instances))
	for _, item := range snap.Instances {
		if item.Instance == "" {
			return nil, nil, 0, 0, 0, 0, ErrSnapshot
		}
		if _, exists := rows[item.Instance]; exists {
			return nil, nil, 0, 0, 0, 0, ErrSnapshot
		}
		rows[item.Instance] = &instanceRow{
			instance: item.Instance,
			released: item.Released,
			weight:   item.Weight,
			epoch:    item.Epoch,
			revision: item.Revision,
			batchID:  item.BatchID,
		}
	}

	batches := make(map[uint64]*rolloutRow, len(snap.Batches))
	openCount := 0
	maxID := uint64(0)
	for _, item := range snap.Batches {
		if item.ID == 0 || len(item.Instances) == 0 {
			return nil, nil, 0, 0, 0, 0, ErrSnapshot
		}
		if _, exists := batches[item.ID]; exists {
			return nil, nil, 0, 0, 0, 0, ErrSnapshot
		}
		seen := make(map[string]struct{}, len(item.Instances))
		for _, instance := range item.Instances {
			if instance == "" {
				return nil, nil, 0, 0, 0, 0, ErrSnapshot
			}
			if _, duplicate := seen[instance]; duplicate {
				return nil, nil, 0, 0, 0, 0, ErrSnapshot
			}
			seen[instance] = struct{}{}
		}
		batches[item.ID] = &rolloutRow{
			id:        item.ID,
			instances: cloneStrings(item.Instances),
			weight:    item.Weight,
			epoch:     item.Epoch,
			committed: item.Committed,
			revision:  item.Revision,
		}
		if item.Committed {
			if item.Weight <= 0 || item.Epoch == 0 || item.Revision == 0 || item.Revision > snap.Revision {
				return nil, nil, 0, 0, 0, 0, ErrSnapshot
			}
		} else {
			if item.Weight <= 0 || item.Epoch == 0 || item.Revision == 0 || item.Revision > snap.Revision {
				return nil, nil, 0, 0, 0, 0, ErrSnapshot
			}
			openCount++
		}
		if item.ID > maxID {
			maxID = item.ID
		}
	}
	if len(batches) > 0 && snap.NextPlan < maxID {
		return nil, nil, 0, 0, 0, 0, ErrSnapshot
	}

	released, totalWeight := 0, 0
	for _, row := range rows {
		if !row.released {
			continue
		}
		batch, ok := batches[row.batchID]
		if !ok || !batch.committed {
			return nil, nil, 0, 0, 0, 0, ErrSnapshot
		}
		contains := false
		for _, instance := range batch.instances {
			if instance == row.instance {
				contains = true
				break
			}
		}
		if !contains {
			return nil, nil, 0, 0, 0, 0, ErrSnapshot
		}
		released++
		totalWeight += row.weight
	}

	for _, batch := range batches {
		batch.released = 0
	}
	for _, row := range rows {
		if row.released {
			batches[row.batchID].released++
		}
	}
	overLimit := 0
	for _, batch := range batches {
		if batch.committed && len(batch.instances) > snap.Config.BatchLimit {
			overLimit += batch.released
		}
	}
	if released != snap.ReleasedCount || totalWeight != snap.TotalWeight || overLimit != snap.OverLimit {
		return nil, nil, 0, 0, 0, 0, ErrSnapshot
	}

	tmp := &CanaryRolloutQuota{
		cfg:          snap.Config,
		revision:     snap.Revision,
		epoch:        snap.Epoch,
		nextPlan:     snap.NextPlan,
		rows:         rows,
		batches:      batches,
		stats:        snap.Stats,
		lastRollout:  snap.LastRollout,
		lastRollback: snap.LastRollback,
		lastEpoch:    snap.LastEpoch,
		openCount:    openCount,
		released:     released,
		totalWeight:  totalWeight,
		overLimit:    overLimit,
	}
	if tmp.validateStateLocked() != nil {
		return nil, nil, 0, 0, 0, 0, ErrSnapshot
	}
	return rows, batches, openCount, released, totalWeight, overLimit, nil
}

func (q *CanaryRolloutQuota) validateStateLocked() error {
	if !validConfig(q.cfg) || q.epoch == 0 || q.openCount < 0 || q.released < 0 ||
		q.totalWeight < 0 || q.overLimit < 0 {
		return ErrInvariant
	}

	if q.stats.Registered != int64(len(q.rows)) {
		return ErrInvariant
	}
	countReleased, countWeight := 0, 0
	maxID := uint64(0)
	for id, batch := range q.batches {
		if id == 0 || id != batch.id || len(batch.instances) == 0 {
			return ErrInvariant
		}
		if id > maxID {
			maxID = id
		}
		seen := make(map[string]struct{}, len(batch.instances))
		for _, instance := range batch.instances {
			if instance == "" {
				return ErrInvariant
			}
			if _, duplicate := seen[instance]; duplicate {
				return ErrInvariant
			}
			seen[instance] = struct{}{}
			if _, ok := q.rows[instance]; !ok {
				return ErrInvariant
			}
		}
		if batch.committed {
			if batch.weight <= 0 || batch.epoch == 0 || batch.revision == 0 || batch.revision > q.revision {
				return ErrInvariant
			}
			released := 0
			for _, instance := range batch.instances {
				row := q.rows[instance]
				if row.released && row.batchID == batch.id {
					released++
				}
			}
			if batch.released != released {
				return ErrInvariant
			}
		} else if batch.released != 0 {
			return ErrInvariant
		}
	}
	if len(q.batches) > 0 && q.nextPlan < maxID {
		return ErrInvariant
	}

	openCount := 0
	for id := range q.batches {
		if !q.batches[id].committed {
			openCount++
		}
	}
	if openCount != q.openCount {
		return ErrInvariant
	}

	for name, row := range q.rows {
		if name == "" || row.instance != name || row.revision == 0 || row.revision > q.revision {
			return ErrInvariant
		}
		if row.released {
			if row.weight <= 0 || row.epoch == 0 || row.batchID == 0 {
				return ErrInvariant
			}
			batch, ok := q.batches[row.batchID]
			if !ok || !batch.committed || row.weight != batch.weight || row.epoch != batch.epoch {
				return ErrInvariant
			}
			found := false
			for _, instance := range batch.instances {
				if instance == name {
					found = true
					break
				}
			}
			if !found {
				return ErrInvariant
			}
			countReleased++
			countWeight += row.weight
		} else if row.weight != 0 || row.epoch != 0 || row.batchID != 0 {
			return ErrInvariant
		}
	}
	if countReleased != q.released || countWeight != q.totalWeight {
		return ErrInvariant
	}

	overLimit := 0
	for _, batch := range q.batches {
		if batch.committed && len(batch.instances) > q.cfg.BatchLimit {
			overLimit += batch.released
		}
	}
	if overLimit != q.overLimit {
		return ErrInvariant
	}
	if q.stats.Released < 0 || q.stats.RolledBack < 0 || q.stats.Epochs < 0 ||
		q.stats.Rejected < 0 || q.stats.Restores < 0 {
		return ErrInvariant
	}
	return nil
}

// Config returns the bounds the ledger was built with.
func (q *CanaryRolloutQuota) Config() Config {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive. The batch limit may be tightened below batches already committed:
// the affected instances keep their traffic and the excess is reported.
func (q *CanaryRolloutQuota) Configure(cfg Config) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	if !validConfig(cfg) {
		return q.rejectLocked(ErrConfig)
	}
	q.cfg = cfg
	q.recomputeOverLimitLocked()
	return nil
}

// Revision reports the current revision.
func (q *CanaryRolloutQuota) Revision() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.revision
}

// Epoch reports the current rollout epoch.
func (q *CanaryRolloutQuota) Epoch() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.epoch
}

// AdvanceEpoch moves the rollout epoch strictly forward.
func (q *CanaryRolloutQuota) AdvanceEpoch(next uint64) (EpochView, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if next <= q.epoch {
		return EpochView{}, q.rejectLocked(ErrStaleEpoch)
	}
	q.epoch = next
	q.revision++
	q.stats.Epochs++
	q.lastEpoch = EpochView{Epoch: next, Revision: q.revision}
	q.syncStatsLocked()
	return q.lastEpoch, nil
}

// RegisterInstance registers one instance.
func (q *CanaryRolloutQuota) RegisterInstance(instance string) (InstanceView, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if instance == "" {
		return InstanceView{}, q.rejectLocked(ErrArgument)
	}
	if _, ok := q.rows[instance]; ok {
		return InstanceView{}, q.rejectLocked(ErrInstanceExists)
	}
	if len(q.rows) >= q.cfg.MaxInstances {
		return InstanceView{}, q.rejectLocked(ErrInstanceLimit)
	}

	q.revision++
	row := &instanceRow{instance: instance, revision: q.revision}
	q.rows[instance] = row
	q.stats.Registered++
	q.noteRegisteredNameLocked(instance)
	q.invalidatePendingLocked()
	q.syncStatsLocked()
	return viewOf(row), nil
}

// Instance reports one registered instance.
func (q *CanaryRolloutQuota) Instance(instance string) (InstanceView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	row, ok := q.rows[instance]
	if !ok {
		return InstanceView{}, false
	}
	return viewOf(row), true
}

// Instances lists every registered instance in ascending order.
func (q *CanaryRolloutQuota) Instances() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return cloneStrings(q.allNamesLocked())
}

// InstanceCount reports how many instances are registered.
func (q *CanaryRolloutQuota) InstanceCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.rows)
}

// BeginBatch prepares one rollout batch. The instances must be non-empty,
// unique, registered and not yet released, the batch must fit the batch limit
// and the plan budget, and the epoch must equal the current rollout epoch.
// Preparing a batch does not change the revision or the instance table.
func (q *CanaryRolloutQuota) BeginBatch(instances []string, weight int, epoch uint64) (RolloutPlan, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if err := q.validateBatchLocked(instances, weight, epoch); err != nil {
		return RolloutPlan{}, q.rejectLocked(err)
	}
	if q.openCount >= q.cfg.MaxBatches {
		return RolloutPlan{}, q.rejectLocked(ErrPlanLimit)
	}

	q.nextPlan++
	row := &rolloutRow{
		id:        q.nextPlan,
		instances: cloneStrings(instances),
		weight:    weight,
		epoch:     q.epoch,
		revision:  q.revision,
	}
	q.batches[row.id] = row
	q.openCount++
	q.syncStatsLocked()
	return planOf(row), nil
}

// CommitBatch applies one prepared rollout batch. The plan, the given epoch and
// the batch limit must all still belong to the revision at which the plan was
// prepared. On success every instance is released with the batch weight and
// epoch.
func (q *CanaryRolloutQuota) CommitBatch(id uint64, epoch uint64) (RolloutReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	row, ok := q.batches[id]
	if !ok || row.committed {
		return RolloutReport{}, q.rejectLocked(ErrPlanNotFound)
	}
	if epoch != q.epoch || row.epoch != q.epoch {
		return RolloutReport{}, q.rejectLocked(ErrStaleEpoch)
	}
	if row.revision != q.revision {
		return RolloutReport{}, q.rejectLocked(errStaleRevision)
	}
	if len(row.instances) > q.cfg.BatchLimit {
		return RolloutReport{}, q.rejectLocked(ErrBatchLimit)
	}
	if row.weight <= 0 || row.weight > q.cfg.MaxWeight {
		return RolloutReport{}, q.rejectLocked(ErrWeight)
	}
	for _, instance := range row.instances {
		current, found := q.rows[instance]
		if !found {
			return RolloutReport{}, q.rejectLocked(ErrInstanceNotFound)
		}
		if current.released {
			return RolloutReport{}, q.rejectLocked(ErrAlreadyReleased)
		}
	}

	report := q.commitLocked(row)
	q.syncStatsLocked()
	return report, nil
}

// AbortBatch drops one open plan without touching any instance.
func (q *CanaryRolloutQuota) AbortBatch(id uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	row, ok := q.batches[id]
	if !ok || row.committed {
		return q.rejectLocked(ErrPlanNotFound)
	}
	delete(q.batches, id)
	q.openCount--
	q.syncStatsLocked()
	return nil
}

// Release prepares and commits one rollout batch in a single call.
func (q *CanaryRolloutQuota) Release(instances []string, weight int, epoch uint64) (RolloutReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if err := q.validateBatchLocked(instances, weight, epoch); err != nil {
		return RolloutReport{}, q.rejectLocked(err)
	}

	q.nextPlan++
	row := &rolloutRow{
		id:        q.nextPlan,
		instances: cloneStrings(instances),
		weight:    weight,
		epoch:     q.epoch,
		revision:  q.revision + 1,
	}
	q.batches[row.id] = row
	report := q.commitLocked(row)
	q.syncStatsLocked()
	return report, nil
}

// Rollback takes one released instance out of the rollout. The given epoch must
// equal the current rollout epoch.
func (q *CanaryRolloutQuota) Rollback(instance string, epoch uint64) (RollbackReport, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if instance == "" {
		return RollbackReport{}, q.rejectLocked(ErrArgument)
	}
	row, ok := q.rows[instance]
	if !ok {
		return RollbackReport{}, q.rejectLocked(ErrInstanceNotFound)
	}
	if !row.released {
		return RollbackReport{}, q.rejectLocked(ErrNotReleased)
	}
	if epoch != q.epoch {
		return RollbackReport{}, q.rejectLocked(ErrStaleEpoch)
	}

	oldWeight := row.weight
	oldBatch := row.batchID
	q.revision++
	row.released = false
	row.weight = 0
	row.epoch = 0
	row.revision = q.revision
	row.batchID = 0
	q.released--
	q.totalWeight -= oldWeight
	q.stats.RolledBack++

	if batch, found := q.batches[oldBatch]; found && batch.committed {
		if batch.released > 0 {
			batch.released--
		}
		if len(batch.instances) > q.cfg.BatchLimit && q.overLimit > 0 {
			q.overLimit--
		}
	}

	q.lastRollback = RollbackReport{
		Instance: instance,
		Epoch:    q.epoch,
		Released: q.released,
		Weight:   0,
		Scanned:  q.scanned(1),
		Revision: q.revision,
	}
	q.invalidateReleasedLocked()
	q.invalidatePendingLocked()
	q.removeTrafficLocked(instance)
	q.syncStatsLocked()
	return q.lastRollback, nil
}

// Weight reports the traffic weight of one released instance.
func (q *CanaryRolloutQuota) Weight(instance string) (int, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	row, ok := q.rows[instance]
	if !ok || !row.released {
		return 0, false
	}
	return row.weight, true
}

// Released lists every released instance in ascending order.
func (q *CanaryRolloutQuota) Released() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return cloneStrings(q.releasedIDsLocked())
}

// ReleasedCount reports how many instances are released.
func (q *CanaryRolloutQuota) ReleasedCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.released
}

// Pending lists every registered but not yet released instance in ascending
// order.
func (q *CanaryRolloutQuota) Pending() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	return cloneStrings(q.pendingIDsLocked())
}

// PendingCount reports how many instances are still pending.
func (q *CanaryRolloutQuota) PendingCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.rows) - q.released
}

// TotalWeight reports the sum of the traffic weights of all released
// instances.
func (q *CanaryRolloutQuota) TotalWeight() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.totalWeight
}

// Traffic lists the traffic weight of every released instance in ascending
// instance order.
func (q *CanaryRolloutQuota) Traffic() []TrafficView {
	q.mu.Lock()
	defer q.mu.Unlock()
	rows := q.trafficLocked()
	return cloneTraffic(rows)
}

// OverLimit reports how many released instances belong to committed batches
// that are larger than the current batch limit. Tightening the batch limit
// below a committed batch keeps the traffic and reports the excess here.
func (q *CanaryRolloutQuota) OverLimit() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.overLimit
}

// Batch reports one rollout batch, open or committed.
func (q *CanaryRolloutQuota) Batch(id uint64) (RolloutPlan, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	row, ok := q.batches[id]
	if !ok {
		return RolloutPlan{}, false
	}
	return planOf(row), true
}

// Batches lists every open rollout plan in ascending plan number order.
func (q *CanaryRolloutQuota) Batches() []RolloutPlan {
	q.mu.Lock()
	defer q.mu.Unlock()
	ids := make([]uint64, 0, q.openCount)
	for id, row := range q.batches {
		if !row.committed {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]RolloutPlan, 0, len(ids))
	for _, id := range ids {
		out = append(out, planOf(q.batches[id]))
	}
	return out
}

// BatchCount reports how many rollout plans are open.
func (q *CanaryRolloutQuota) BatchCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.openCount
}

// CommittedBatches lists every committed batch in ascending batch number order.
func (q *CanaryRolloutQuota) CommittedBatches() []RolloutPlan {
	q.mu.Lock()
	defer q.mu.Unlock()
	ids := make([]uint64, 0, len(q.batches)-q.openCount)
	for id, row := range q.batches {
		if row.committed {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]RolloutPlan, 0, len(ids))
	for _, id := range ids {
		out = append(out, planOf(q.batches[id]))
	}
	return out
}

// Snapshot exports the ledger as opaque bytes.
func (q *CanaryRolloutQuota) Snapshot() ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	payload := q.snapshotPayloadLocked()
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	sum := sha256.Sum256(body)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  body,
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole ledger with one exported earlier. The bounds,
// revision, rollout epoch, instance table with release flags and weights, open
// and committed batches, over-limit history and counters of the snapshot are
// restored together; a malformed payload is rejected atomically.
func (q *CanaryRolloutQuota) Restore(data []byte) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	envelope, payload, err := decodeSnapshot(data)
	if err != nil {
		return q.rejectLocked(ErrSnapshot)
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return q.rejectLocked(ErrSnapshot)
	}
	sum := sha256.Sum256(payload)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return q.rejectLocked(ErrSnapshot)
	}

	var snap snapshotPayload
	if err := decodeStrict(payload, &snap); err != nil || !validConfig(snap.Config) {
		return q.rejectLocked(ErrSnapshot)
	}
	rows, batches, openCount, released, totalWeight, overLimit, err := rebuildSnapshot(&snap)
	if err != nil {
		return q.rejectLocked(ErrSnapshot)
	}

	q.cfg = snap.Config
	q.revision = snap.Revision
	q.epoch = snap.Epoch
	q.nextPlan = snap.NextPlan
	q.rows = rows
	q.batches = batches
	q.openCount = openCount
	q.released = released
	q.totalWeight = totalWeight
	q.overLimit = overLimit
	q.stats = snap.Stats
	q.stats.Restores++
	q.lastRollout = snap.LastRollout
	q.lastRollback = snap.LastRollback
	q.lastEpoch = snap.LastEpoch
	q.invalidateAllLocked()
	_ = q.trafficLocked()
	return nil
}

// Validate checks the internal consistency of the ledger.
func (q *CanaryRolloutQuota) Validate() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := q.validateStateLocked(); err != nil {
		return ErrInvariant
	}
	return nil
}

// Summary reports the shape of the ledger.
func (q *CanaryRolloutQuota) Summary() Summary {
	q.mu.Lock()
	defer q.mu.Unlock()
	return Summary{
		Instances: len(q.rows),
		Released:  q.released,
		Pending:   len(q.rows) - q.released,
		Batches:   q.openCount,
		Over:      q.overLimit,
		Epoch:     q.epoch,
		Revision:  q.revision,
	}
}

// Stats reports the counters of the ledger.
func (q *CanaryRolloutQuota) Stats() Stats {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.stats
}

// LastRollout reports the most recent accepted rollout batch.
func (q *CanaryRolloutQuota) LastRollout() RolloutReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastRollout
}

// LastRollback reports the most recent accepted rollback.
func (q *CanaryRolloutQuota) LastRollback() RollbackReport {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastRollback
}

// LastEpoch reports the most recent accepted epoch advance.
func (q *CanaryRolloutQuota) LastEpoch() EpochView {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.lastEpoch
}

package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

// FreezeSubject stops one subject from sealing, issuing handles and opening
// fields until it is thawed.
func (l *SealedFieldLedger) FreezeSubject(subject string) (SubjectView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.subjects[subject]
	if !ok {
		l.stats.Rejects++
		return SubjectView{}, ErrSubjectUnknown
	}
	entry.view.State = SubjectFrozen
	return entry.view, nil
}

// ThawSubject reactivates one frozen subject.
func (l *SealedFieldLedger) ThawSubject(subject string) (SubjectView, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.subjects[subject]
	if !ok {
		l.stats.Rejects++
		return SubjectView{}, ErrSubjectUnknown
	}
	entry.view.State = SubjectActive
	return entry.view, nil
}

// SealField seals one field value under the current key epoch. A subject keeps
// at most one record per field; re-sealing the same value reuses that record
// and re-sealing a different value is rejected.
func (l *SealedFieldLedger) SealField(subject, field, value string) (FieldRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.stats.Seals++
	if subject == "" || field == "" || value == "" {
		l.stats.Rejects++
		return FieldRecord{}, ErrInvalidArgument
	}
	if len(value) > l.limits.MaxFieldBytes {
		l.stats.Rejects++
		return FieldRecord{}, ErrFieldTooLarge
	}

	subjectEntry, ok := l.subjects[subject]
	if !ok {
		l.stats.Rejects++
		return FieldRecord{}, ErrSubjectUnknown
	}
	if subjectEntry.view.State == SubjectFrozen {
		l.stats.Rejects++
		return FieldRecord{}, ErrSubjectFrozen
	}

	if existing, exists := subjectEntry.records[field]; exists {
		if existing.value != value {
			l.stats.Rejects++
			return FieldRecord{}, ErrValueMismatch
		}
		l.stats.DedupHits++
		return existing.record, nil
	}

	if l.stats.Records >= l.limits.MaxRecords {
		l.stats.Rejects++
		return FieldRecord{}, ErrRecordCap
	}
	epoch, ok := l.epochs[l.current]
	if !ok || epoch.view.State != EpochActive {
		l.stats.Rejects++
		return FieldRecord{}, ErrEpochUnknown
	}

	record := FieldRecord{
		Subject: subject,
		Field:   field,
		Epoch:   l.current,
		Bytes:   len(value),
		State:   RecordSealed,
	}
	entry := &recordEntry{record: record, value: value}
	subjectEntry.records[field] = entry
	subjectEntry.view.Records = len(subjectEntry.records)

	epoch.records[fieldKey{subject: subject, field: field}] = true
	epoch.view.Records = len(epoch.records)

	l.stats.Records++
	return record, nil
}

// FieldAt returns the public view of one sealed field.
func (l *SealedFieldLedger) FieldAt(subject, field string) (FieldRecord, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	subjectEntry, ok := l.subjects[subject]
	if !ok {
		return FieldRecord{}, false
	}
	record, ok := subjectEntry.records[field]
	if !ok {
		return FieldRecord{}, false
	}
	return record.record, true
}

// IssueHandle grants one lease over a sealed field to its owning subject. The
// handle is always issued against the current key epoch.
func (l *SealedFieldLedger) IssueHandle(subject, field string, lease int) (Handle, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if lease < 1 || lease > l.limits.MaxLeaseTicks {
		l.stats.Rejects++
		return Handle{}, ErrLeaseInvalid
	}
	subjectEntry, ok := l.subjects[subject]
	if !ok {
		l.stats.Rejects++
		return Handle{}, ErrSubjectUnknown
	}
	if subjectEntry.view.State == SubjectFrozen {
		l.stats.Rejects++
		return Handle{}, ErrSubjectFrozen
	}
	record, ok := subjectEntry.records[field]
	if !ok {
		l.stats.Rejects++
		return Handle{}, ErrFieldMissing
	}
	if len(l.handles) >= l.limits.MaxHandles {
		l.stats.Rejects++
		return Handle{}, ErrHandleCap
	}
	if len(subjectEntry.handles) >= l.limits.MaxHandlesPerSubject {
		l.stats.Rejects++
		return Handle{}, ErrHandleCap
	}
	epoch, ok := l.epochs[l.current]
	if !ok || epoch.view.State != EpochActive {
		l.stats.Rejects++
		return Handle{}, ErrEpochUnknown
	}

	l.seq++
	handleID := fmt.Sprintf("h-%0*d", handleIDWidth, l.seq)
	handle := Handle{
		ID:         handleID,
		Subject:    subject,
		Field:      field,
		Epoch:      l.current,
		LeaseUntil: l.now + lease,
		State:      HandleLive,
	}
	l.handles[handleID] = &handleEntry{handle: handle, value: record.value}

	subjectEntry.handles[handleID] = true
	subjectEntry.view.Handles = len(subjectEntry.handles)

	epoch.handles[handleID] = true
	epoch.view.Handles = len(epoch.handles)

	l.stats.Handles++
	l.stats.LiveHandles++
	return handle, nil
}

// OpenField opens one sealed field through a handle. The handle must belong to
// the subject, must not be shredded, the subject must be active, the lease must
// still be inside its deadline, and the bound key epoch must not be retired.
// The returned value is read from the canonical sealed record, so the three
// ledgers never diverge.
func (l *SealedFieldLedger) OpenField(handleID, claimedSubject string) (OpenResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stored, ok := l.handles[handleID]
	if !ok {
		l.stats.Rejects++
		return OpenResult{}, ErrHandleUnknown
	}
	handle := stored.handle

	if handle.Subject != claimedSubject {
		l.stats.Rejects++
		return OpenResult{}, ErrHandleForeign
	}
	if handle.State == HandleShredded {
		l.stats.Rejects++
		return OpenResult{}, ErrHandleRetired
	}

	subjectEntry, ok := l.subjects[handle.Subject]
	if !ok {
		l.stats.Rejects++
		return OpenResult{}, ErrSubjectUnknown
	}
	if subjectEntry.view.State == SubjectFrozen {
		l.stats.Rejects++
		return OpenResult{}, ErrSubjectFrozen
	}

	if l.now > handle.LeaseUntil {
		l.stats.Rejects++
		return OpenResult{}, ErrHandleExpired
	}

	epoch, ok := l.epochs[handle.Epoch]
	if !ok {
		l.stats.Rejects++
		return OpenResult{}, ErrEpochUnknown
	}
	if epoch.view.State == EpochRetired {
		l.stats.Rejects++
		return OpenResult{}, ErrEpochRetired
	}

	record, ok := subjectEntry.records[handle.Field]
	if !ok {
		l.stats.Rejects++
		return OpenResult{}, ErrFieldMissing
	}

	l.stats.Opens++
	return OpenResult{
		Handle:  handle.ID,
		Subject: handle.Subject,
		Field:   handle.Field,
		Value:   record.value,
	}, nil
}

// RenewHandle extends one handle lease from the current tick. An expired or
// shredded handle can never be renewed.
func (l *SealedFieldLedger) RenewHandle(handleID string, lease int) (Handle, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if lease < 1 || lease > l.limits.MaxLeaseTicks {
		l.stats.Rejects++
		return Handle{}, ErrLeaseInvalid
	}
	stored, ok := l.handles[handleID]
	if !ok {
		l.stats.Rejects++
		return Handle{}, ErrHandleUnknown
	}
	handle := &stored.handle
	if handle.State == HandleShredded {
		l.stats.Rejects++
		return *handle, ErrHandleRetired
	}
	if l.now > handle.LeaseUntil {
		l.stats.Rejects++
		return *handle, ErrHandleExpired
	}

	handle.LeaseUntil = l.now + lease
	return *handle, nil
}

// ShredHandle retires one handle. A shredded handle never opens a field again.
func (l *SealedFieldLedger) ShredHandle(handleID string) (Handle, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	stored, ok := l.handles[handleID]
	if !ok {
		l.stats.Rejects++
		return Handle{}, ErrHandleUnknown
	}
	handle := &stored.handle
	if handle.State == HandleShredded {
		l.stats.Rejects++
		return *handle, ErrHandleRetired
	}

	handle.State = HandleShredded
	if epoch, ok := l.epochs[handle.Epoch]; ok {
		delete(epoch.handles, handle.ID)
		epoch.view.Handles = len(epoch.handles)
	}
	l.stats.LiveHandles--
	l.stats.Shreds++
	return *handle, nil
}

// HandleAt returns the public view of one handle.
func (l *SealedFieldLedger) HandleAt(handleID string) (Handle, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	stored, ok := l.handles[handleID]
	if !ok {
		return Handle{}, false
	}
	return stored.handle, true
}

// buildPayloadLocked snapshots every ledger book into the serializable
// payload. Slices are emitted in a fixed order so exports are deterministic.
func (l *SealedFieldLedger) buildPayloadLocked() ledgerPayload {
	payload := ledgerPayload{
		Limits:  l.limits,
		Now:     l.now,
		Seq:     l.seq,
		Current: l.current,
		Stats:   l.stats,
	}

	subjectNames := make([]string, 0, len(l.subjects))
	for name := range l.subjects {
		subjectNames = append(subjectNames, name)
	}
	sort.Strings(subjectNames)
	for _, name := range subjectNames {
		entry := l.subjects[name]
		payload.Subjects = append(payload.Subjects, entry.view)

		fields := make([]string, 0, len(entry.records))
		for field := range entry.records {
			fields = append(fields, field)
		}
		sort.Strings(fields)
		for _, field := range fields {
			record := entry.records[field]
			payload.Records = append(payload.Records, sealedRecordPayload{
				Record: record.record,
				Value:  record.value,
			})
		}
	}

	epochIDs := make([]uint64, 0, len(l.epochs))
	for id := range l.epochs {
		epochIDs = append(epochIDs, id)
	}
	sort.Slice(epochIDs, func(i, j int) bool { return epochIDs[i] < epochIDs[j] })
	for _, id := range epochIDs {
		payload.Epochs = append(payload.Epochs, l.epochs[id].view)
	}

	handleIDs := make([]string, 0, len(l.handles))
	for id := range l.handles {
		handleIDs = append(handleIDs, id)
	}
	sort.Strings(handleIDs)
	for _, id := range handleIDs {
		payload.Handles = append(payload.Handles, l.handles[id].handle)
	}

	return payload
}

// ExportSealed writes the ledger as one canonical JSON custody payload with an
// embedded SHA-256 integrity hash.
func (l *SealedFieldLedger) ExportSealed() ([]byte, error) {
	l.mu.Lock()
	payload := l.buildPayloadLocked()
	l.mu.Unlock()

	raw, err := marshalLedgerPayload(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	payload.Integrity = hex.EncodeToString(sum[:])
	return marshalLedgerPayload(payload)
}

// ledgerCandidate is a fully validated replacement state built from a
// payload. It never aliases the live ledger until installation.
type ledgerCandidate struct {
	limits   VaultLimits
	now      int
	seq      uint64
	current  uint64
	stats    LedgerStats
	subjects map[string]*subjectEntry
	epochs   map[uint64]*epochEntry
	handles  map[string]*handleEntry
}

// verifyLedgerIntegrity recomputes the hash over the canonical payload with
// the integrity field cleared.
func verifyLedgerIntegrity(payload ledgerPayload) bool {
	stored := payload.Integrity
	if stored == "" {
		return false
	}
	canonical := payload
	canonical.Integrity = ""
	raw, err := marshalLedgerPayload(canonical)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]) == stored
}

// decodeLedgerPayload parses, integrity-verifies and cross-checks a custody
// artifact. Any inconsistency yields ErrBadLedger and no live state is read
// or modified.
func decodeLedgerPayload(data []byte) (*ledgerCandidate, error) {
	if len(data) == 0 {
		return nil, ErrBadLedger
	}

	var payload ledgerPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, ErrBadLedger
	}
	if !verifyLedgerIntegrity(payload) {
		return nil, ErrBadLedger
	}
	if !validVaultLimits(payload.Limits) || payload.Now < 0 || payload.Current == 0 {
		return nil, ErrBadLedger
	}
	if len(payload.Subjects) > payload.Limits.MaxSubjects ||
		len(payload.Records) > payload.Limits.MaxRecords ||
		len(payload.Handles) > payload.Limits.MaxHandles ||
		len(payload.Epochs) > payload.Limits.MaxEpochs {
		return nil, ErrBadLedger
	}
	handlesPerSubject := make(map[string]int, len(payload.Subjects))
	for _, view := range payload.Handles {
		handlesPerSubject[view.Subject]++
		if view.LeaseUntil < 0 || view.LeaseUntil > payload.Now+payload.Limits.MaxLeaseTicks {
			return nil, ErrBadLedger
		}
	}
	for _, count := range handlesPerSubject {
		if count > payload.Limits.MaxHandlesPerSubject {
			return nil, ErrBadLedger
		}
	}
	for _, item := range payload.Records {
		if item.Record.Bytes > payload.Limits.MaxFieldBytes {
			return nil, ErrBadLedger
		}
	}
	if payload.Stats.Subjects < 0 || payload.Stats.Records < 0 || payload.Stats.Handles < 0 ||
		payload.Stats.LiveHandles < 0 || payload.Stats.Seals < 0 || payload.Stats.Opens < 0 ||
		payload.Stats.Rebinds < 0 || payload.Stats.Shreds < 0 || payload.Stats.Rotations < 0 ||
		payload.Stats.Retirements < 0 || payload.Stats.DedupHits < 0 || payload.Stats.Rejects < 0 {
		return nil, ErrBadLedger
	}

	candidate := &ledgerCandidate{
		limits:   payload.Limits,
		now:      payload.Now,
		seq:      payload.Seq,
		current:  payload.Current,
		stats:    payload.Stats,
		subjects: make(map[string]*subjectEntry, len(payload.Subjects)),
		epochs:   make(map[uint64]*epochEntry, len(payload.Epochs)),
		handles:  make(map[string]*handleEntry, len(payload.Handles)),
	}

	for _, view := range payload.Subjects {
		if view.Subject == "" {
			return nil, ErrBadLedger
		}
		if view.State != SubjectActive && view.State != SubjectFrozen {
			return nil, ErrBadLedger
		}
		if _, dup := candidate.subjects[view.Subject]; dup {
			return nil, ErrBadLedger
		}
		candidate.subjects[view.Subject] = &subjectEntry{
			view:    view,
			records: make(map[string]*recordEntry),
			handles: make(map[string]bool),
		}
	}

	activeEpochs := 0
	for _, view := range payload.Epochs {
		if view.Epoch == 0 {
			return nil, ErrBadLedger
		}
		switch view.State {
		case EpochActive:
			activeEpochs++
		case EpochRetiring, EpochRetired:
		default:
			return nil, ErrBadLedger
		}
		if _, dup := candidate.epochs[view.Epoch]; dup {
			return nil, ErrBadLedger
		}
		candidate.epochs[view.Epoch] = &epochEntry{
			view:    view,
			records: make(map[fieldKey]bool),
			handles: make(map[string]bool),
		}
	}
	currentEpoch, currentOK := candidate.epochs[payload.Current]
	if !currentOK || currentEpoch.view.State != EpochActive || activeEpochs != 1 {
		return nil, ErrBadLedger
	}

	recordKeys := make(map[fieldKey]bool, len(payload.Records))
	for _, item := range payload.Records {
		record := item.Record
		if record.Subject == "" || record.Field == "" || record.State != RecordSealed {
			return nil, ErrBadLedger
		}
		subject, ok := candidate.subjects[record.Subject]
		if !ok {
			return nil, ErrBadLedger
		}
		epoch, ok := candidate.epochs[record.Epoch]
		if !ok {
			return nil, ErrBadLedger
		}
		if record.Bytes != len(item.Value) {
			return nil, ErrBadLedger
		}
		key := fieldKey{subject: record.Subject, field: record.Field}
		if recordKeys[key] {
			return nil, ErrBadLedger
		}
		recordKeys[key] = true
		subject.records[record.Field] = &recordEntry{record: record, value: item.Value}
		epoch.records[key] = true
	}

	liveHandles := 0
	for _, view := range payload.Handles {
		if view.ID == "" || view.Subject == "" || view.Field == "" {
			return nil, ErrBadLedger
		}
		if view.State != HandleLive && view.State != HandleShredded {
			return nil, ErrBadLedger
		}
		subject, ok := candidate.subjects[view.Subject]
		if !ok {
			return nil, ErrBadLedger
		}
		record, ok := subject.records[view.Field]
		if !ok {
			return nil, ErrBadLedger
		}
		epoch, ok := candidate.epochs[view.Epoch]
		if !ok {
			return nil, ErrBadLedger
		}
		if _, dup := candidate.handles[view.ID]; dup {
			return nil, ErrBadLedger
		}
		candidate.handles[view.ID] = &handleEntry{handle: view, value: record.value}
		subject.handles[view.ID] = true
		if view.State == HandleLive {
			liveHandles++
			epoch.handles[view.ID] = true
		}
	}

	// Reconcile every public count against the rebuilt indexes. The three
	// books must agree inside the artifact before it is allowed to replace
	// the live ledger.
	if payload.Stats.Subjects != len(candidate.subjects) ||
		payload.Stats.Records != len(payload.Records) ||
		payload.Stats.Handles != len(candidate.handles) ||
		payload.Stats.LiveHandles != liveHandles {
		return nil, ErrBadLedger
	}
	for _, view := range payload.Subjects {
		entry := candidate.subjects[view.Subject]
		if entry.view.Records != len(entry.records) || entry.view.Handles != len(entry.handles) {
			return nil, ErrBadLedger
		}
		entry.view.Records = len(entry.records)
		entry.view.Handles = len(entry.handles)
	}
	for _, view := range payload.Epochs {
		entry := candidate.epochs[view.Epoch]
		if entry.view.Records != len(entry.records) || entry.view.Handles != len(entry.handles) {
			return nil, ErrBadLedger
		}
		entry.view.Records = len(entry.records)
		entry.view.Handles = len(entry.handles)
	}

	return candidate, nil
}

// LoadSealed replaces the whole ledger state with one payload. A malformed or
// internally inconsistent payload is rejected without touching the current
// state.
func (l *SealedFieldLedger) LoadSealed(data []byte) error {
	candidate, err := decodeLedgerPayload(data)
	if err != nil {
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = candidate.limits
	l.now = candidate.now
	l.seq = candidate.seq
	l.current = candidate.current
	l.stats = candidate.stats
	l.subjects = candidate.subjects
	l.epochs = candidate.epochs
	l.handles = candidate.handles
	return nil
}

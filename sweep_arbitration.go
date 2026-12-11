package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"
)

// objectGroup is the set of manifest versions one object has in a sweep.
// present records which collected replicas published the object when the
// sweep has at most 64 replicas; larger sweeps fall back to a map.
type objectGroup struct {
	entries   []*ManifestEntry
	present   uint64
	largeMask map[string]struct{}
}

// OpenSweep opens a new reconciliation sweep at the given epoch. Epochs must
// advance and no other sweep may still be collecting.
func (r *ReplicaManifestReconciler) OpenSweep(epoch uint64) (Sweep, error) {
	if epoch == 0 {
		return Sweep{}, ErrInvalidArgument
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, existing := range r.sweeps {
		if existing.sweep.State == SweepCollecting || existing.sweep.State == SweepQuorum {
			return Sweep{}, ErrSweepOpen
		}
	}
	if epoch <= r.lastEpoch {
		return Sweep{}, ErrInvalidArgument
	}

	expected := make(map[string]uint64)
	for replicaID, state := range r.replicas {
		if !state.replica.Retired {
			expected[replicaID] = state.incarnation
		}
	}

	sweepID := fmt.Sprintf("sweep-%d", r.nextSweep)
	r.nextSweep++
	r.lastEpoch = epoch

	state := &sweepState{
		sweep: Sweep{
			SweepID:    sweepID,
			Epoch:      epoch,
			State:      SweepCollecting,
			Collected:  0,
			Replicas:   len(expected),
			Generation: 1,
		},
		expected:    expected,
		watermarks:  make(map[string]uint64),
		manifests:   make(map[string][]*ManifestEntry),
		ticketIDs:   make([]string, 0),
		openVersion: r.manifestVersion,
	}
	if len(expected) == 0 {
		state.sweep.State = SweepQuorum
	}
	r.sweeps[sweepID] = state
	r.stats.Sweeps++
	return state.sweep, nil
}

// CollectReplica freezes one replica's watermark into an open sweep. When the
// last replica is collected the sweep reaches quorum and stops accepting new
// collections.
func (r *ReplicaManifestReconciler) CollectReplica(sweepID, replicaID string) (Sweep, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.sweeps[sweepID]
	if !ok {
		return Sweep{}, ErrSweepNotFound
	}
	if state.sweep.State != SweepCollecting {
		return Sweep{}, ErrSweepSealed
	}

	replica, ok := r.replicas[replicaID]
	if !ok {
		return Sweep{}, ErrReplicaNotFound
	}
	if replica.replica.Retired {
		return Sweep{}, ErrReplicaRetired
	}
	expectedIncarnation, expected := state.expected[replicaID]
	if !expected || expectedIncarnation != replica.incarnation {
		return Sweep{}, ErrReplicaNotCollected
	}
	if _, alreadyCollected := state.watermarks[replicaID]; alreadyCollected {
		return Sweep{}, ErrInvalidArgument
	}

	// Freeze the manifest. Entry values are immutable after publication and a
	// dominating republication installs a fresh snapshot, so this view cannot
	// be changed by later publications.
	state.manifests[replicaID] = replica.frozenSnapshot()
	state.watermarks[replicaID] = replica.replica.Watermark
	state.sweep.Collected++
	state.sweep.Generation++
	if state.sweep.Collected >= state.sweep.Replicas {
		state.sweep.State = SweepQuorum
	}
	return state.sweep, nil
}

// Adjudicate seals one sweep at quorum, decides a single dominant version per
// object and drafts conflict or missing repair tickets within the comparison
// and ticket budgets.
func (r *ReplicaManifestReconciler) Adjudicate(sweepID string) (Sweep, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.sweeps[sweepID]
	if !ok {
		return Sweep{}, ErrSweepNotFound
	}
	switch state.sweep.State {
	case SweepCollecting:
		return Sweep{}, ErrQuorumIncomplete
	case SweepAdjudicated, SweepArchived:
		return Sweep{}, ErrSweepSealed
	case SweepQuorum:
		// Continue below.
	default:
		return Sweep{}, ErrInvalidArgument
	}

	// All expected replicas must be frozen in the sweep. This also makes a
	// partially loaded or otherwise inconsistent quorum fail closed.
	for replicaID := range state.expected {
		if _, collected := state.watermarks[replicaID]; !collected {
			return Sweep{}, ErrQuorumIncomplete
		}
	}

	// If no manifest or incarnation changed since the sweep opened, the frozen
	// manifests are exactly the active set the incremental index describes.
	// The conclusion can then be taken from the index without rescanning all
	// objects.
	if r.aggregateValid &&
		state.openVersion == r.manifestVersion &&
		r.aggregateVersion == r.manifestVersion &&
		sameIncarnations(state.expected, r.activeIncarnations) {
		return r.adjudicateAggregateLocked(state)
	}

	replicaIDs := make([]string, 0, len(state.expected))
	for replicaID := range state.expected {
		replicaIDs = append(replicaIDs, replicaID)
	}
	sort.Strings(replicaIDs)

	replicaIndex := make(map[string]int, len(replicaIDs))
	for index, replicaID := range replicaIDs {
		replicaIndex[replicaID] = index
	}
	useMask := len(replicaIDs) <= 64

	groups := make(map[string]*objectGroup)
	objectOrder := make([]string, 0)
	for _, replicaID := range replicaIDs {
		manifest := state.manifests[replicaID]
		for _, entry := range manifest {
			group := groups[entry.ObjectID]
			if group == nil {
				group = &objectGroup{}
				groups[entry.ObjectID] = group
				objectOrder = append(objectOrder, entry.ObjectID)
			}
			group.entries = append(group.entries, entry)
			if useMask {
				group.present |= uint64(1) << uint(replicaIndex[replicaID])
			} else {
				if group.largeMask == nil {
					group.largeMask = make(map[string]struct{}, 4)
				}
				group.largeMask[entry.ReplicaID] = struct{}{}
			}
		}
	}

	objects := len(objectOrder)
	dominant := 0
	conflicts := 0
	missing := 0
	ticketCount := 0
	comparisons := int64(0)
	templates := make([]ticketTemplate, 0)

	appendTicket := func(objectID, replicaID, kind string, vector VersionVector) {
		if ticketCount < r.limits.MaxTickets {
			templates = append(templates, ticketTemplate{
				objectID:  objectID,
				replicaID: replicaID,
				kind:      kind,
				vector:    vector,
			})
		}
		ticketCount++
	}

	for _, objectID := range objectOrder {
		group := groups[objectID]
		entries := group.entries
		var winner *ManifestEntry
		objectConflict := false
		objectDominant := false

		if len(entries) == 1 {
			winner = entries[0]
			objectDominant = true
		} else {
			maxEpoch := entries[0].Vector.Epoch
			maxRevision := entries[0].Vector.Revision
			for _, entry := range entries[1:] {
				if entry.Vector.Epoch > maxEpoch {
					maxEpoch = entry.Vector.Epoch
				}
				if entry.Vector.Revision > maxRevision {
					maxRevision = entry.Vector.Revision
				}
			}

			// A version can dominate every other entry only when it carries
			// both global maxima. All other shapes are concurrent.
			var candidate *ManifestEntry
			foundMaximum := false
			sameDigest := true
			for _, entry := range entries {
				if entry.Vector.Epoch != maxEpoch || entry.Vector.Revision != maxRevision {
					continue
				}
				if !foundMaximum {
					candidate = entry
					foundMaximum = true
					continue
				}
				if entry.Digest != candidate.Digest {
					sameDigest = false
				}
			}

			if foundMaximum && sameDigest {
				winner = candidate
				objectDominant = true
			} else {
				objectConflict = true
				conflicts++
				comparisons++
				if foundMaximum {
					winner = candidate
				}
				if comparisons > int64(r.limits.MaxCompare) {
					return Sweep{}, ErrCompareBudget
				}
			}
		}

		if objectConflict {
			var ticketVector VersionVector
			if winner != nil {
				ticketVector = winner.Vector
			}
			appendTicket(objectID, "", TicketConflict, ticketVector)
		}

		objectMissing := 0
		if useMask {
			for index, missingReplica := range replicaIDs {
				if group.present&(uint64(1)<<uint(index)) != 0 {
					continue
				}
				objectMissing++
				var ticketVector VersionVector
				if winner != nil {
					ticketVector = winner.Vector
				}
				appendTicket(objectID, missingReplica, TicketMissing, ticketVector)
			}
		} else {
			for _, missingReplica := range replicaIDs {
				if _, present := group.largeMask[missingReplica]; present {
					continue
				}
				objectMissing++
				var ticketVector VersionVector
				if winner != nil {
					ticketVector = winner.Vector
				}
				appendTicket(objectID, missingReplica, TicketMissing, ticketVector)
			}
		}
		missing += objectMissing
		// A winner only becomes the object's fact when every collected
		// replica published that object. A missing replica is an open repair
		// item, so the object is not counted as dominant yet.
		if objectDominant && objectMissing == 0 {
			dominant++
		}
	}

	if ticketCount > r.limits.MaxTickets {
		return Sweep{}, ErrTicketCap
	}

	return r.commitAdjudicationLocked(state, objects, dominant, conflicts, missing, comparisons, templates)
}

// adjudicateAggregateLocked turns the incremental index into a conclusion.
// It only materializes the outstanding conflict and missing issues.
func (r *ReplicaManifestReconciler) adjudicateAggregateLocked(state *sweepState) (Sweep, error) {
	comparisons := int64(r.conflictTotal)
	if comparisons > int64(r.limits.MaxCompare) {
		return Sweep{}, ErrCompareBudget
	}
	ticketCount := r.conflictTotal + r.missingTotal
	if ticketCount > r.limits.MaxTickets {
		return Sweep{}, ErrTicketCap
	}

	templates := make([]ticketTemplate, 0, ticketCount)
	if len(r.conflictIssues) > 0 {
		objectIDs := make([]string, 0, len(r.conflictIssues))
		for objectID := range r.conflictIssues {
			objectIDs = append(objectIDs, objectID)
		}
		sort.Strings(objectIDs)
		for _, objectID := range objectIDs {
			templates = append(templates, ticketTemplate{
				objectID: objectID,
				kind:     TicketConflict,
				vector:   r.conflictIssues[objectID],
			})
		}
	}
	if len(r.missingIssues) > 0 {
		keys := make([]missingIssueKey, 0, len(r.missingIssues))
		for key := range r.missingIssues {
			keys = append(keys, key)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].objectID != keys[j].objectID {
				return keys[i].objectID < keys[j].objectID
			}
			return keys[i].replicaID < keys[j].replicaID
		})
		for _, key := range keys {
			templates = append(templates, ticketTemplate{
				objectID:  key.objectID,
				replicaID: key.replicaID,
				kind:      TicketMissing,
				vector:    r.missingIssues[key],
			})
		}
	}

	return r.commitAdjudicationLocked(state, r.objectsTotal, r.dominantTotal,
		r.conflictTotal, r.missingTotal, comparisons, templates)
}

// commitAdjudicationLocked installs a fully computed conclusion after every
// budget has been satisfied.
func (r *ReplicaManifestReconciler) commitAdjudicationLocked(
	state *sweepState,
	objects, dominant, conflicts, missing int,
	comparisons int64,
	templates []ticketTemplate,
) (Sweep, error) {
	if comparisons > int64(r.limits.MaxCompare) {
		return Sweep{}, ErrCompareBudget
	}
	if len(templates) > r.limits.MaxTickets {
		return Sweep{}, ErrTicketCap
	}

	ticketCount := len(templates)
	for index, template := range templates {
		sequence := r.seq + uint64(index)
		ticket := &RepairTicket{
			TicketID:  fmt.Sprintf("ticket-%d", sequence),
			SweepID:   state.sweep.SweepID,
			ObjectID:  template.objectID,
			ReplicaID: template.replicaID,
			Kind:      template.kind,
			State:     TicketDrafted,
			Vector:    template.vector,
			Sequence:  sequence,
		}
		r.tickets[ticket.TicketID] = ticket
		state.ticketIDs = append(state.ticketIDs, ticket.TicketID)
	}
	r.seq += uint64(ticketCount)
	r.stats.Tickets += ticketCount
	r.stats.Conflicts += conflicts
	r.stats.Missing += missing
	r.stats.Comparisons += comparisons

	state.sweep.Objects = objects
	state.sweep.Dominant = dominant
	state.sweep.Conflicts = conflicts
	state.sweep.Missing = missing
	state.sweep.Tickets = ticketCount
	state.sweep.State = SweepAdjudicated
	state.sweep.Generation++
	// The frozen manifests are no longer needed once the conclusion is
	// sealed; dropping them keeps repeated sweeps from growing resident
	// memory without bound. The frozen watermarks remain part of the record.
	state.manifests = nil

	return state.sweep, nil
}

// ArchiveSweep archives one adjudicated sweep so the next epoch can open.
func (r *ReplicaManifestReconciler) ArchiveSweep(sweepID string) (Sweep, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.sweeps[sweepID]
	if !ok {
		return Sweep{}, ErrSweepNotFound
	}
	switch state.sweep.State {
	case SweepArchived:
		return Sweep{}, ErrSweepSealed
	case SweepCollecting:
		return Sweep{}, ErrQuorumIncomplete
	case SweepAdjudicated:
		// Continue below.
	default:
		return Sweep{}, ErrInvalidArgument
	}

	state.sweep.State = SweepArchived
	state.sweep.Generation++
	state.expected = nil
	state.manifests = nil
	return state.sweep, nil
}

// RepairTicketOf returns one repair ticket.
func (r *ReplicaManifestReconciler) RepairTicketOf(ticketID string) (RepairTicket, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ticket, ok := r.tickets[ticketID]
	if !ok {
		return RepairTicket{}, false
	}
	return *ticket, true
}

// TicketsOf lists the repair tickets drafted by one sweep in sequence order.
func (r *ReplicaManifestReconciler) TicketsOf(sweepID string) []RepairTicket {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.sweeps[sweepID]
	if !ok {
		return nil
	}
	tickets := make([]RepairTicket, 0, len(state.ticketIDs))
	for _, ticketID := range state.ticketIDs {
		if ticket, ok := r.tickets[ticketID]; ok {
			tickets = append(tickets, *ticket)
		}
	}
	return tickets
}

// DispatchTicket moves one drafted repair ticket to its dispatched state.
func (r *ReplicaManifestReconciler) DispatchTicket(ticketID string) (RepairTicket, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	ticket, ok := r.tickets[ticketID]
	if !ok {
		return RepairTicket{}, ErrTicketNotFound
	}
	if ticket.State != TicketDrafted {
		return RepairTicket{}, ErrTicketState
	}
	ticket.State = TicketDispatched
	r.stats.Dispatched++
	return *ticket, nil
}

// SweepOf returns one sweep.
func (r *ReplicaManifestReconciler) SweepOf(sweepID string) (Sweep, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state, ok := r.sweeps[sweepID]
	if !ok {
		return Sweep{}, false
	}
	return state.sweep, true
}

var stateMagic = [8]byte{'R', 'M', 'R', 'E', 'C', 'O', 'N', '1'}

const (
	stateVersion     = uint32(1)
	stateHeaderSize  = 8 + 4 + 8 + sha256.Size
	stateDigestBytes = sha256.Size
)

type exportedReplica struct {
	Replica     Replica
	Incarnation uint64
	Entries     []ManifestEntry
}

type exportedSweep struct {
	Sweep      Sweep
	Expected   map[string]uint64
	Watermarks map[string]uint64
	Manifests  map[string][]ManifestEntry
	TicketIDs  []string
}

type exportedState struct {
	Limits          ReconcileLimits
	Seq             uint64
	NextSweep       uint64
	LastEpoch       uint64
	NextIncarnation uint64
	Replicas        []exportedReplica
	Sweeps          []exportedSweep
	Tickets         []RepairTicket
	Stats           ReconcileStats
}

// ExportState exports replicas, watermarks, sweeps, tickets and counters as an
// opaque byte string.
func (r *ReplicaManifestReconciler) ExportState() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	exported := exportedState{
		Limits:          r.limits,
		Seq:             r.seq,
		NextSweep:       r.nextSweep,
		LastEpoch:       r.lastEpoch,
		NextIncarnation: r.nextIncarnation,
		Stats:           r.stats,
	}

	replicaIDs := make([]string, 0, len(r.replicas))
	for replicaID := range r.replicas {
		replicaIDs = append(replicaIDs, replicaID)
	}
	sort.Strings(replicaIDs)
	for _, replicaID := range replicaIDs {
		state := r.replicas[replicaID]
		entries := make([]ManifestEntry, 0, len(state.order))
		for _, objectID := range state.order {
			if entry, ok := state.entries[objectID]; ok {
				entries = append(entries, *entry)
			}
		}
		exported.Replicas = append(exported.Replicas, exportedReplica{
			Replica:     state.replica,
			Incarnation: state.incarnation,
			Entries:     entries,
		})
	}

	sweepIDs := make([]string, 0, len(r.sweeps))
	for sweepID := range r.sweeps {
		sweepIDs = append(sweepIDs, sweepID)
	}
	sort.Strings(sweepIDs)
	for _, sweepID := range sweepIDs {
		state := r.sweeps[sweepID]
		manifests := make(map[string][]ManifestEntry, len(state.manifests))
		for replicaID, manifest := range state.manifests {
			entries := make([]ManifestEntry, 0, len(manifest))
			for _, entry := range manifest {
				entries = append(entries, *entry)
			}
			manifests[replicaID] = entries
		}
		exported.Sweeps = append(exported.Sweeps, exportedSweep{
			Sweep:      state.sweep,
			Expected:   state.expected,
			Watermarks: state.watermarks,
			Manifests:  manifests,
			TicketIDs:  state.ticketIDs,
		})
	}

	ticketIDs := make([]string, 0, len(r.tickets))
	for ticketID := range r.tickets {
		ticketIDs = append(ticketIDs, ticketID)
	}
	sort.Slice(ticketIDs, func(i, j int) bool {
		return r.tickets[ticketIDs[i]].Sequence < r.tickets[ticketIDs[j]].Sequence
	})
	for _, ticketID := range ticketIDs {
		exported.Tickets = append(exported.Tickets, *r.tickets[ticketID])
	}

	payload, err := json.Marshal(exported)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(payload)
	data := make([]byte, stateHeaderSize+len(payload))
	copy(data[:8], stateMagic[:])
	binary.BigEndian.PutUint32(data[8:12], stateVersion)
	binary.BigEndian.PutUint64(data[12:20], uint64(len(payload)))
	copy(data[20:20+stateDigestBytes], digest[:])
	copy(data[stateHeaderSize:], payload)
	return data, nil
}

// LoadState replaces the whole reconciler state with an exported state after
// validating it completely. A malformed payload leaves the state untouched.
func (r *ReplicaManifestReconciler) LoadState(data []byte) error {
	if len(data) < stateHeaderSize {
		return ErrBadState
	}
	if string(data[:8]) != string(stateMagic[:]) {
		return ErrBadState
	}
	if binary.BigEndian.Uint32(data[8:12]) != stateVersion {
		return ErrBadState
	}
	payloadLen := binary.BigEndian.Uint64(data[12:20])
	if payloadLen != uint64(len(data)-stateHeaderSize) {
		return ErrBadState
	}
	payload := data[stateHeaderSize:]
	digest := sha256.Sum256(payload)
	if string(digest[:]) != string(data[20:20+stateDigestBytes]) {
		return ErrBadState
	}

	var exported exportedState
	if err := json.Unmarshal(payload, &exported); err != nil {
		return ErrBadState
	}
	restored, err := buildFromExported(exported)
	if err != nil {
		return ErrBadState
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.limits = restored.limits
	r.seq = restored.seq
	r.nextSweep = restored.nextSweep
	r.lastEpoch = restored.lastEpoch
	r.nextIncarnation = restored.nextIncarnation
	r.manifestVersion = 0
	r.replicas = restored.replicas
	r.sweeps = restored.sweeps
	r.tickets = restored.tickets
	r.stats = restored.stats
	r.rebuildAggregateLocked()
	return nil
}

func buildFromExported(exported exportedState) (*ReplicaManifestReconciler, error) {
	if !validReconcileLimits(exported.Limits) {
		return nil, ErrBadState
	}
	if exported.Seq == 0 || exported.NextSweep == 0 || exported.NextIncarnation == 0 {
		return nil, ErrBadState
	}

	restored := &ReplicaManifestReconciler{
		limits:          exported.Limits,
		seq:             exported.Seq,
		nextSweep:       exported.NextSweep,
		lastEpoch:       exported.LastEpoch,
		nextIncarnation: exported.NextIncarnation,
		replicas:        make(map[string]*replicaState, len(exported.Replicas)),
		sweeps:          make(map[string]*sweepState, len(exported.Sweeps)),
		tickets:         make(map[string]*RepairTicket, len(exported.Tickets)),
		stats:           exported.Stats,
	}

	totalEntries := 0
	maxIncarnation := uint64(0)
	for _, replica := range exported.Replicas {
		public := replica.Replica
		if public.ReplicaID == "" || public.Generation == 0 || replica.Incarnation == 0 {
			return nil, ErrBadState
		}
		if _, duplicate := restored.replicas[public.ReplicaID]; duplicate {
			return nil, ErrBadState
		}
		state := &replicaState{
			replica:        public,
			incarnation:    replica.Incarnation,
			entries:        make(map[string]*ManifestEntry, len(replica.Entries)),
			order:          make([]string, 0, len(replica.Entries)),
			entriesVersion: 1,
		}
		for index := range replica.Entries {
			entry := replica.Entries[index]
			if entry.ReplicaID != public.ReplicaID || entry.ObjectID == "" || entry.Digest == "" || entry.Generation == 0 {
				return nil, ErrBadState
			}
			if entry.Vector.Epoch > public.Watermark {
				return nil, ErrBadState
			}
			if _, duplicate := state.entries[entry.ObjectID]; duplicate {
				return nil, ErrBadState
			}
			stored := entry
			state.entries[entry.ObjectID] = &stored
			state.order = append(state.order, entry.ObjectID)
		}
		if public.Entries != len(state.entries) {
			return nil, ErrBadState
		}
		totalEntries += len(state.entries)
		if replica.Incarnation > maxIncarnation {
			maxIncarnation = replica.Incarnation
		}
		restored.replicas[public.ReplicaID] = state
	}
	if restored.nextIncarnation <= maxIncarnation {
		return nil, ErrBadState
	}

	maxSequence := uint64(0)
	for _, ticket := range exported.Tickets {
		if ticket.TicketID == "" || ticket.SweepID == "" || ticket.ObjectID == "" || ticket.Sequence == 0 {
			return nil, ErrBadState
		}
		switch ticket.Kind {
		case TicketMissing, TicketConflict:
		default:
			return nil, ErrBadState
		}
		switch ticket.State {
		case TicketDrafted, TicketDispatched, TicketApplied, TicketVoided:
		default:
			return nil, ErrBadState
		}
		if _, duplicate := restored.tickets[ticket.TicketID]; duplicate {
			return nil, ErrBadState
		}
		if ticket.Sequence > maxSequence {
			maxSequence = ticket.Sequence
		}
		stored := ticket
		restored.tickets[ticket.TicketID] = &stored
	}
	if restored.seq <= maxSequence {
		return nil, ErrBadState
	}

	for _, sweep := range exported.Sweeps {
		public := sweep.Sweep
		if public.SweepID == "" || public.Epoch == 0 || public.Generation == 0 {
			return nil, ErrBadState
		}
		switch public.State {
		case SweepCollecting, SweepQuorum, SweepAdjudicated, SweepArchived:
		default:
			return nil, ErrBadState
		}
		if _, duplicate := restored.sweeps[public.SweepID]; duplicate {
			return nil, ErrBadState
		}
		state := &sweepState{
			sweep:      public,
			expected:   sweep.Expected,
			watermarks: sweep.Watermarks,
			ticketIDs:  append([]string(nil), sweep.TicketIDs...),
			// A restored sweep may have frozen manifests that differ from the
			// replica state stored alongside it. Force the full frozen-manifest
			// path rather than trusting the freshly rebuilt index.
			openVersion: ^uint64(0),
		}
		if public.State == SweepCollecting || public.State == SweepQuorum {
			if state.expected == nil || state.watermarks == nil {
				return nil, ErrBadState
			}
			if public.Replicas != len(state.expected) {
				return nil, ErrBadState
			}
			if public.Collected != len(state.watermarks) {
				return nil, ErrBadState
			}
			if public.State == SweepQuorum && public.Collected != public.Replicas {
				return nil, ErrBadState
			}
			if public.State == SweepCollecting && public.Collected >= public.Replicas && public.Replicas != 0 {
				return nil, ErrBadState
			}
			state.manifests = make(map[string][]*ManifestEntry, len(sweep.Manifests))
			for replicaID, entries := range sweep.Manifests {
				if _, expected := state.expected[replicaID]; !expected {
					return nil, ErrBadState
				}
				watermark, collected := state.watermarks[replicaID]
				if !collected {
					return nil, ErrBadState
				}
				manifest := make([]*ManifestEntry, 0, len(entries))
				seen := make(map[string]struct{}, len(entries))
				for index := range entries {
					entry := entries[index]
					if entry.ReplicaID != replicaID || entry.ObjectID == "" || entry.Digest == "" || entry.Generation == 0 {
						return nil, ErrBadState
					}
					if entry.Vector.Epoch > watermark {
						return nil, ErrBadState
					}
					if _, duplicate := seen[entry.ObjectID]; duplicate {
						return nil, ErrBadState
					}
					seen[entry.ObjectID] = struct{}{}
					stored := entry
					manifest = append(manifest, &stored)
				}
				state.manifests[replicaID] = manifest
			}
			for replicaID := range state.expected {
				if _, collected := state.watermarks[replicaID]; !collected {
					return nil, ErrBadState
				}
				if public.State == SweepQuorum {
					if _, frozen := state.manifests[replicaID]; !frozen {
						return nil, ErrBadState
					}
				}
			}
		} else {
			// Adjudicated and archived sweeps no longer need frozen
			// manifests, but may carry their watermarks for audit.
			state.manifests = make(map[string][]*ManifestEntry, len(sweep.Manifests))
		}
		for _, ticketID := range state.ticketIDs {
			ticket, exists := restored.tickets[ticketID]
			if !exists || ticket.SweepID != public.SweepID {
				return nil, ErrBadState
			}
		}
		restored.sweeps[public.SweepID] = state
	}
	for _, ticket := range restored.tickets {
		if _, exists := restored.sweeps[ticket.SweepID]; !exists {
			return nil, ErrBadState
		}
	}

	// Recompute the counters that are derivable from the restored facts.
	restored.stats.Replicas = len(restored.replicas)
	restored.stats.Entries = totalEntries
	restored.stats.Sweeps = len(restored.sweeps)
	restored.stats.Tickets = len(restored.tickets)
	return restored, nil
}

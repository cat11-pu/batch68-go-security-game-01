package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"unicode/utf8"
)

// Negotiate exchanges one partner view with a member port. A matching partner
// key moves the member to synced; a mismatching key moves it to standby.
func (a *LacpAggregator) Negotiate(portID string, partner PartnerInfo) (MemberView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	member, ok := a.members[portID]
	if !ok {
		return MemberView{}, a.rejectLocked(ErrMemberNotFound)
	}
	if partner.SystemID == "" || partner.PortNumber <= 0 {
		return member.view, a.rejectLocked(ErrInvalidArgument)
	}

	bundle := a.bundles[member.view.BundleID]
	if bundle == nil || member.view.Generation != bundle.view.Generation {
		return member.view, a.rejectLocked(ErrBadState)
	}

	compared := 1
	member.view.Compared = compared
	a.stats.Compares += int64(compared)

	member.view.PartnerSystem = partner.SystemID
	member.view.PartnerKey = partner.Key
	member.view.PartnerPort = partner.PortNumber
	member.view.PartnerPriority = partner.PortPriority
	member.view.LastSeenMicros = a.clockMicros

	if partner.Key != bundle.view.ActorKey {
		a.transitionMemberLocked(bundle, member, MemberStandby)
		return member.view, a.rejectLocked(ErrPartnerMismatch)
	}

	a.transitionMemberLocked(bundle, member, MemberSynced)
	a.stats.Negotiates++
	return member.view, nil
}

// StartCollecting moves one synchronized member into the collecting state.
func (a *LacpAggregator) StartCollecting(portID string) (MemberView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	member, ok := a.members[portID]
	if !ok {
		return MemberView{}, a.rejectLocked(ErrMemberNotFound)
	}
	if member.view.State == MemberExpired {
		return member.view, a.rejectLocked(ErrMemberExpired)
	}
	if member.view.State != MemberSynced {
		return member.view, a.rejectLocked(ErrNotSynchronized)
	}

	bundle := a.bundles[member.view.BundleID]
	if bundle == nil || member.view.Generation != bundle.view.Generation {
		return member.view, a.rejectLocked(ErrBadState)
	}

	a.transitionMemberLocked(bundle, member, MemberCollecting)
	return member.view, nil
}

// StartDistributing moves one collecting member into the distributing state.
// Every member that has entered negotiation must already be collecting or
// distributing; a port still in the initial detached state has no negotiated
// view yet.
func (a *LacpAggregator) StartDistributing(portID string) (MemberView, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	member, ok := a.members[portID]
	if !ok {
		return MemberView{}, a.rejectLocked(ErrMemberNotFound)
	}
	if member.view.State == MemberExpired {
		return member.view, a.rejectLocked(ErrMemberExpired)
	}
	if member.view.State != MemberCollecting {
		return member.view, a.rejectLocked(ErrNotCollecting)
	}

	bundle := a.bundles[member.view.BundleID]
	if bundle == nil || member.view.Generation != bundle.view.Generation {
		return member.view, a.rejectLocked(ErrBadState)
	}
	if bundle.view.Members == 0 || !a.negotiatedMembersReadyLocked(bundle) {
		return member.view, a.rejectLocked(ErrBundleNotReady)
	}

	a.transitionMemberLocked(bundle, member, MemberDistributing)
	return member.view, nil
}

// AdvanceClock moves the aggregation clock forward and expires every member
// whose synchronization window has elapsed.
func (a *LacpAggregator) AdvanceClock(nowMicros int64) (ExpireResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if nowMicros < a.clockMicros {
		return ExpireResult{NowMicros: a.clockMicros}, a.rejectLocked(ErrInvalidArgument)
	}
	a.clockMicros = nowMicros

	result := ExpireResult{NowMicros: nowMicros}
	windowMicros := a.policy.SyncWindowMicros
	for _, bundleID := range a.bundleOrder {
		bundle := a.bundles[bundleID]
		for _, portID := range bundle.memberIDs {
			member := a.members[portID]
			if !isFreshnessTrackedState(member.view.State) {
				continue
			}
			if nowMicros-member.view.LastSeenMicros < windowMicros {
				continue
			}
			a.transitionMemberLocked(bundle, member, MemberExpired)
			result.Expired++
			a.stats.Expirations++
		}
	}
	return result, nil
}

// ExportState seals bundles, members, generations, timers and counters into an
// opaque byte string. The encoding is not part of the API contract.
func (a *LacpAggregator) ExportState() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	export := lacpExport{
		Policy: a.policy,
		Clock:  a.clockMicros,
		Stats:  a.stats,
	}
	export.Bundles = make([]BundleView, 0, len(a.bundleOrder))
	for _, bundleID := range a.bundleOrder {
		export.Bundles = append(export.Bundles, a.bundles[bundleID].view)
	}
	export.Members = make([]MemberView, 0, len(a.members))
	for _, bundleID := range a.bundleOrder {
		bundle := a.bundles[bundleID]
		for _, portID := range bundle.memberIDs {
			export.Members = append(export.Members, a.members[portID].view)
		}
	}
	payload, err := marshalLacpExport(export)
	if err != nil {
		return nil, err
	}
	checksum := sha256.Sum256(payload)
	envelope := lacpEnvelope{
		Format:   lacpExportEnvelopeFormat,
		Version:  1,
		Payload:  payload,
		Checksum: hex.EncodeToString(checksum[:]),
	}
	return json.Marshal(envelope)
}

// ImportState replaces the whole aggregator state with an export after
// validating the complete payload. A malformed payload leaves the aggregator
// untouched.
func (a *LacpAggregator) ImportState(data []byte) error {
	export, err := decodeLacpExport(data)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	bundles := make(map[string]*bundleEntry, len(export.Bundles))
	bundleOrder := make([]string, 0, len(export.Bundles))
	for index := range export.Bundles {
		bundleView := export.Bundles[index]
		bundles[bundleView.BundleID] = &bundleEntry{
			view:      bundleView,
			memberIDs: make([]string, 0, bundleView.Members),
		}
		bundleOrder = append(bundleOrder, bundleView.BundleID)
	}

	members := make(map[string]*memberEntry, len(export.Members))
	for index := range export.Members {
		memberView := export.Members[index]
		bundle := bundles[memberView.BundleID]
		members[memberView.PortID] = &memberEntry{view: memberView}
		bundle.memberIDs = append(bundle.memberIDs, memberView.PortID)
	}

	a.policy = export.Policy
	a.clockMicros = export.Clock
	a.bundleOrder = bundleOrder
	a.bundles = bundles
	a.members = members
	a.stats = export.Stats
	return nil
}

// lacpExport is the internal form sealed inside the opaque export envelope. It
// carries the clock, bundle generations and member timers so a resumed
// aggregator keeps the same accounting point.
type lacpExport struct {
	Policy  LacpPolicy
	Clock   int64
	Bundles []BundleView
	Members []MemberView
	Stats   LacpStats
}

const lacpExportEnvelopeFormat = "gsb-lacp-export-v1"

type lacpEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

// marshalLacpExport encodes the payload that ExportState seals into its opaque
// envelope.
func marshalLacpExport(exp lacpExport) ([]byte, error) {
	return json.Marshal(exp)
}

func isFreshnessTrackedState(state string) bool {
	return state == MemberSynced ||
		state == MemberCollecting ||
		state == MemberDistributing
}

func (a *LacpAggregator) negotiatedMembersReadyLocked(bundle *bundleEntry) bool {
	for _, portID := range bundle.memberIDs {
		member := a.members[portID]
		if member.view.State == MemberDetached {
			continue
		}
		if member.view.State != MemberCollecting && member.view.State != MemberDistributing {
			return false
		}
	}
	return true
}

func decodeLacpExport(data []byte) (lacpExport, error) {
	var export lacpExport
	payload := data

	var envelope lacpEnvelope
	if err := json.Unmarshal(data, &envelope); err == nil && envelope.Format == lacpExportEnvelopeFormat {
		if len(envelope.Payload) == 0 || envelope.Version != 1 {
			return lacpExport{}, ErrBadState
		}
		checksum := sha256.Sum256(envelope.Payload)
		if hex.EncodeToString(checksum[:]) != envelope.Checksum {
			return lacpExport{}, ErrBadState
		}
		payload = envelope.Payload
	}

	if !utf8.Valid(payload) {
		return lacpExport{}, ErrBadState
	}
	if err := json.Unmarshal(payload, &export); err != nil {
		return lacpExport{}, ErrBadState
	}
	if !validLacpPolicy(export.Policy) || export.Clock < 0 {
		return lacpExport{}, ErrBadState
	}
	if err := validateLacpExport(&export); err != nil {
		return lacpExport{}, ErrBadState
	}
	return export, nil
}

func validateLacpExport(export *lacpExport) error {
	if export.Stats.Bundles < 0 || export.Stats.Members < 0 ||
		export.Stats.Negotiating < 0 || export.Stats.Synced < 0 ||
		export.Stats.Collecting < 0 || export.Stats.Distributing < 0 ||
		export.Stats.Standby < 0 || export.Stats.Expired < 0 ||
		export.Stats.Generations < 0 || export.Stats.Negotiates < 0 ||
		export.Stats.Expirations < 0 || export.Stats.Rejected < 0 ||
		export.Stats.Compares < 0 {
		return ErrBadState
	}

	bundles := make(map[string]*BundleView, len(export.Bundles))
	generationChanges := int64(0)
	for index := range export.Bundles {
		bundle := &export.Bundles[index]
		if bundle.BundleID == "" || bundle.ActorKey <= 0 || bundle.Generation == 0 {
			return ErrBadState
		}
		if _, exists := bundles[bundle.BundleID]; exists {
			return ErrBadState
		}
		if bundle.Members < 0 || bundle.Synced < 0 ||
			bundle.Collecting < 0 || bundle.Distributing < 0 {
			return ErrBadState
		}
		bundles[bundle.BundleID] = bundle
		generationChanges += int64(bundle.Generation - 1)
	}

	stateCounts := make(map[string]int)
	membersByBundle := make(map[string][]MemberView)
	seenPorts := make(map[string]struct{}, len(export.Members))
	for index := range export.Members {
		member := &export.Members[index]
		if member.PortID == "" || member.BundleID == "" ||
			member.ActorPort <= 0 || member.Generation == 0 ||
			member.LastSeenMicros < 0 || member.LastSeenMicros > export.Clock ||
			member.Compared < 0 || !validMemberState(member.State) {
			return ErrBadState
		}
		if _, exists := seenPorts[member.PortID]; exists {
			return ErrBadState
		}
		seenPorts[member.PortID] = struct{}{}

		bundle, ok := bundles[member.BundleID]
		if !ok || member.Generation != bundle.Generation {
			return ErrBadState
		}
		switch member.State {
		case MemberSynced, MemberCollecting, MemberDistributing, MemberExpired:
			if member.PartnerSystem == "" || member.PartnerPort <= 0 ||
				member.PartnerKey != bundle.ActorKey || member.Compared <= 0 {
				return ErrBadState
			}
		case MemberStandby:
			if member.PartnerSystem == "" || member.PartnerPort <= 0 || member.Compared <= 0 {
				return ErrBadState
			}
		case MemberDetached, MemberNegotiating:
			if member.PartnerSystem != "" || member.PartnerKey != 0 ||
				member.PartnerPort != 0 || member.PartnerPriority != 0 ||
				member.LastSeenMicros != 0 || member.Compared != 0 {
				return ErrBadState
			}
		}
		stateCounts[member.State]++
		membersByBundle[member.BundleID] = append(membersByBundle[member.BundleID], *member)
	}

	if export.Stats.Bundles != len(export.Bundles) ||
		export.Stats.Members != len(export.Members) ||
		export.Stats.Generations != generationChanges {
		return ErrBadState
	}
	if export.Stats.Negotiating != stateCounts[MemberNegotiating] ||
		export.Stats.Synced != stateCounts[MemberSynced] ||
		export.Stats.Collecting != stateCounts[MemberCollecting] ||
		export.Stats.Distributing != stateCounts[MemberDistributing] ||
		export.Stats.Standby != stateCounts[MemberStandby] ||
		export.Stats.Expired != stateCounts[MemberExpired] {
		return ErrBadState
	}

	for bundleID, bundle := range bundles {
		members := membersByBundle[bundleID]
		if len(members) != bundle.Members {
			return ErrBadState
		}

		var synced, collecting, distributing int
		for _, member := range members {
			switch member.State {
			case MemberSynced:
				synced++
			case MemberCollecting:
				collecting++
			case MemberDistributing:
				distributing++
			}
		}
		if bundle.Synced != synced ||
			bundle.Collecting != collecting ||
			bundle.Distributing != distributing ||
			bundle.State != deriveBundleState(bundle.Members, collecting, distributing) {
			return ErrBadState
		}
	}
	return nil
}

package task

import (
	"bytes"
	"encoding/json"
)

var exportEnvelopeMagic = []byte("GSB-SVID-LINEAGE-STATE-V1\n")

// ExportState exports domains, evidence, lineages, peers and the logical clock
// as an opaque byte string.
func (i *SVIDLineageIssuer) ExportState() ([]byte, error) {
	i.mu.Lock()
	defer i.mu.Unlock()

	state := lineageState{
		Limits:          i.limits,
		Seq:             i.seq,
		Clock:           i.clock,
		Domains:         make([]DomainView, 0, len(i.domains)),
		Evidence:        make([]EvidenceView, 0, i.evidences.len()),
		SVIDs:           make([]SVIDView, 0, i.svids.len()),
		Peers:           make([]PeerBundleView, 0, len(i.peers)),
		EvidenceExpires: make([]int, 0, i.evidences.len()),
		EvidenceTTL:     make([]int, 0, i.evidences.len()),
		SVIDExpires:     make([]int, 0, i.svids.len()),
		SVIDTTL:         make([]int, 0, i.svids.len()),
	}
	for _, domain := range i.domains {
		state.Domains = append(state.Domains, domain.view)
	}
	for position := 0; position < i.evidences.len(); position++ {
		evidence := i.evidences.at(uint32(position))
		state.Evidence = append(state.Evidence, i.evidenceViewLocked(uint32(position)))
		state.EvidenceExpires = append(state.EvidenceExpires, evidence.expires)
		state.EvidenceTTL = append(state.EvidenceTTL, evidence.leaseTTL)
	}
	for position := 0; position < i.svids.len(); position++ {
		document := i.svids.at(uint32(position))
		state.SVIDs = append(state.SVIDs, i.svidViewLocked(uint32(position)))
		state.SVIDExpires = append(state.SVIDExpires, document.expires)
		state.SVIDTTL = append(state.SVIDTTL, document.leaseTTL)
	}
	for _, peer := range i.peers {
		state.Peers = append(state.Peers, peer)
	}

	payload, err := marshalLineageState(state)
	if err != nil {
		return nil, ErrBadIssuance
	}
	sealed := make([]byte, 0, len(exportEnvelopeMagic)+len(payload))
	sealed = append(sealed, exportEnvelopeMagic...)
	sealed = append(sealed, payload...)
	return sealed, nil
}

// ImportState replaces the whole issuer state with an exported state after
// validating the complete payload. A malformed payload leaves the issuer
// untouched.
func (i *SVIDLineageIssuer) ImportState(data []byte) error {
	restored, err := decodeLineageState(data)
	if err != nil {
		return err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.limits = restored.limits
	i.seq = restored.seq
	i.clock = restored.clock
	i.domains = restored.domains
	i.domainIndex = restored.domainIndex
	i.evidences = restored.evidences
	i.evidenceIDs = restored.evidenceIDs
	i.svids = restored.svids
	i.svidIDs = restored.svidIDs
	i.lineages = restored.lineages
	i.peers = restored.peers
	return nil
}

func decodeLineageState(data []byte) (*SVIDLineageIssuer, error) {
	if len(data) == 0 || !bytes.HasPrefix(data, exportEnvelopeMagic) {
		return nil, ErrBadIssuance
	}
	var state lineageState
	if err := json.Unmarshal(data[len(exportEnvelopeMagic):], &state); err != nil {
		return nil, ErrBadIssuance
	}
	if !validIssuanceLimits(state.Limits) || state.Clock < 0 {
		return nil, ErrBadIssuance
	}
	if len(state.Domains) > state.Limits.MaxDomains ||
		len(state.Evidence) > state.Limits.MaxEvidence ||
		len(state.EvidenceExpires) != len(state.Evidence) ||
		len(state.EvidenceTTL) != len(state.Evidence) ||
		len(state.SVIDExpires) != len(state.SVIDs) ||
		len(state.SVIDTTL) != len(state.SVIDs) {
		return nil, ErrBadIssuance
	}

	restored := NewSVIDLineageIssuer(IssuanceLimits{
		MaxDomains:         1,
		MaxEvidence:        1,
		MaxSVIDsPerLineage: 1,
		MaxLineageDepth:    1,
		MaxLeaseTTL:        1,
	})
	restored.limits = state.Limits
	restored.seq = state.Seq
	restored.clock = state.Clock
	restored.domains = make([]domainEntry, 0, len(state.Domains))
	restored.domainIndex = make(map[string]uint32, len(state.Domains))
	restored.evidenceIDs = newIDIndex(len(state.Evidence))
	restored.svidIDs = newIDIndex(len(state.SVIDs))
	restored.peers = make(map[string]PeerBundleView, len(state.Peers))

	domainNames := make(map[string]struct{}, len(state.Domains))
	for _, view := range state.Domains {
		if view.Name == "" || view.BundleVersion == 0 || !validDomainState(view.State) {
			return nil, ErrBadIssuance
		}
		if _, exists := domainNames[view.Name]; exists {
			return nil, ErrBadIssuance
		}
		domainNames[view.Name] = struct{}{}
		view.SVIDs = 0
		position := uint32(len(restored.domains))
		restored.domains = append(restored.domains, domainEntry{view: view})
		restored.domainIndex[view.Name] = position
	}

	peerNames := make(map[string]struct{}, len(state.Peers))
	for _, view := range state.Peers {
		if view.Peer == "" || view.Domain == "" || view.BundleVersion == 0 || !validPeerState(view.State) {
			return nil, ErrBadIssuance
		}
		if _, exists := restored.domainIndex[view.Domain]; !exists {
			return nil, ErrBadIssuance
		}
		if _, exists := peerNames[view.Peer]; exists {
			return nil, ErrBadIssuance
		}
		peerNames[view.Peer] = struct{}{}
		restored.peers[view.Peer] = view
	}

	ticketIDs := make(map[string]struct{}, len(state.Evidence))
	for index, view := range state.Evidence {
		if view.TicketID == "" || view.Selector == "" || view.RemainingTTL < 0 || !validEvidenceState(view.State) {
			return nil, ErrBadIssuance
		}
		domainPosition, exists := restored.domainIndex[view.Domain]
		if !exists {
			return nil, ErrBadIssuance
		}
		if _, exists := ticketIDs[view.TicketID]; exists {
			return nil, ErrBadIssuance
		}
		ticketIDs[view.TicketID] = struct{}{}
		position := restored.evidences.append(evidenceEntry{
			ticketID: view.TicketID,
			domain:   domainPosition,
			selector: view.Selector,
			state:    view.State,
			expires:  state.EvidenceExpires[index],
			leaseTTL: state.EvidenceTTL[index],
		})
		restored.evidenceIDs.add(hashIdentifier(view.TicketID), position)
	}

	lineageIndex := make(map[string]uint32, len(state.SVIDs))
	for _, view := range state.SVIDs {
		if view.LineageID == "" {
			return nil, ErrBadIssuance
		}
		if _, exists := lineageIndex[view.LineageID]; !exists {
			position := restored.lineages.append(lineageEntry{
				id:      view.LineageID,
				current: invalidRecord,
			})
			lineageIndex[view.LineageID] = position
		}
	}

	svidIDs := make(map[string]uint32, len(state.SVIDs))
	parentIDs := make([]string, len(state.SVIDs))
	for index, view := range state.SVIDs {
		if view.SVIDID == "" || view.Depth < 0 || view.BundleVersion == 0 || view.RemainingTTL < 0 || !validSVIDState(view.State) {
			return nil, ErrBadIssuance
		}
		domainPosition, exists := restored.domainIndex[view.Domain]
		if !exists {
			return nil, ErrBadIssuance
		}
		if _, exists := svidIDs[view.SVIDID]; exists {
			return nil, ErrBadIssuance
		}
		svidIDs[view.SVIDID] = uint32(index)
		parentIDs[index] = view.ParentID
		position := restored.svids.append(svidEntry{
			svidID:        view.SVIDID,
			domain:        domainPosition,
			lineage:       lineageIndex[view.LineageID],
			parent:        invalidRecord,
			child:         invalidRecord,
			depth:         view.Depth,
			bundleVersion: view.BundleVersion,
			state:         view.State,
			expires:       state.SVIDExpires[index],
			leaseTTL:      state.SVIDTTL[index],
		})
		restored.svidIDs.add(hashIdentifier(view.SVIDID), position)
	}

	childByParent := make(map[uint32]uint32, len(state.SVIDs))
	rootCountByLineage := make(map[uint32]int, restored.lineages.len())
	for index, parentID := range parentIDs {
		position := uint32(index)
		document := restored.svids.at(position)
		if parentID == "" {
			if document.depth != 0 {
				return nil, ErrBadIssuance
			}
			rootCountByLineage[document.lineage]++
			continue
		}
		parentPosition, exists := svidIDs[parentID]
		if !exists {
			return nil, ErrBadIssuance
		}
		parent := restored.svids.at(parentPosition)
		if parent.lineage != document.lineage || parent.depth+1 != document.depth {
			return nil, ErrBadIssuance
		}
		if child, exists := childByParent[parentPosition]; exists && child != position {
			return nil, ErrBadIssuance
		}
		childByParent[parentPosition] = position
		parent.child = position
		document.parent = parentPosition
	}

	for lineagePosition := uint32(0); int(lineagePosition) < restored.lineages.len(); lineagePosition++ {
		lineage := restored.lineages.at(lineagePosition)
		if rootCountByLineage[uint32(lineagePosition)] != 1 {
			return nil, ErrBadIssuance
		}
		deepest := invalidRecord
		maxDepth := -1
		currentCandidate := invalidRecord
		allRevoked := true
		memberCount := 0
		for documentPosition := uint32(0); documentPosition < uint32(restored.svids.len()); documentPosition++ {
			document := restored.svids.at(documentPosition)
			if document.lineage != uint32(lineagePosition) {
				continue
			}
			memberCount++
			lineage.count++
			if document.depth > maxDepth {
				maxDepth = document.depth
				deepest = documentPosition
			}
			if document.state == SVIDCurrent || document.state == SVIDExpired {
				if currentCandidate != invalidRecord {
					return nil, ErrBadIssuance
				}
				currentCandidate = documentPosition
			}
			if document.state != SVIDRevoked {
				allRevoked = false
			}
			restored.domains[document.domain].view.SVIDs++
		}
		if memberCount == 0 || memberCount > state.Limits.MaxSVIDsPerLineage || maxDepth > state.Limits.MaxLineageDepth {
			return nil, ErrBadIssuance
		}
		deepestDocument := restored.svids.at(deepest)
		if deepestDocument.child != invalidRecord {
			return nil, ErrBadIssuance
		}
		if allRevoked {
			lineage.revoked = true
			lineage.current = invalidRecord
			continue
		}
		if currentCandidate == invalidRecord {
			if deepestDocument.state != SVIDRevoked {
				return nil, ErrBadIssuance
			}
			lineage.current = invalidRecord
			continue
		}
		currentDocument := restored.svids.at(currentCandidate)
		if currentCandidate != deepest || currentDocument.depth != maxDepth || currentDocument.child != invalidRecord {
			return nil, ErrBadIssuance
		}
		lineage.current = currentCandidate
	}
	return restored, nil
}

func validDomainState(state string) bool {
	return state == DomainOpen || state == DomainClosed
}

func validEvidenceState(state string) bool {
	return state == EvidenceAttested || state == EvidenceRedeemed || state == EvidenceExpired
}

func validSVIDState(state string) bool {
	return state == SVIDCurrent || state == SVIDSuperseded || state == SVIDRevoked || state == SVIDExpired
}

func validPeerState(state string) bool {
	return state == PeerFederated || state == PeerWithdrawn
}

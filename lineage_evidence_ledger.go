package task

import "encoding/json"

// RevokeSVID revokes one identity document. Descendants of the document are
// not revoked by this single-document operation.
func (i *SVIDLineageIssuer) RevokeSVID(svidID string) (SVIDView, error) {
	if svidID == "" {
		return SVIDView{}, ErrSVIDUnknown
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	position, document, ok := i.svidByIDLocked(svidID)
	if !ok {
		return SVIDView{}, ErrSVIDUnknown
	}
	document.state = SVIDRevoked
	lineage := i.lineages.at(document.lineage)
	if lineage.current == position {
		lineage.current = invalidRecord
	}
	return i.svidViewLocked(position), nil
}

// RevokeLineage revokes every document in the lineage of the given document
// and returns how many documents the lineage contains.
func (i *SVIDLineageIssuer) RevokeLineage(svidID string) (int, error) {
	if svidID == "" {
		return 0, ErrSVIDUnknown
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	_, document, ok := i.svidByIDLocked(svidID)
	if !ok {
		return 0, ErrSVIDUnknown
	}
	lineage := i.lineages.at(document.lineage)
	lineage.revoked = true
	lineage.current = invalidRecord

	root := document
	for root.parent != invalidRecord {
		root = i.svids.at(root.parent)
	}
	revoked := 0
	for current := root; ; current = i.svids.at(current.child) {
		current.state = SVIDRevoked
		revoked++
		if current.child == invalidRecord {
			break
		}
	}
	return revoked, nil
}

// FederateBundle records the bundle version one trust domain has published to a
// peer.
func (i *SVIDLineageIssuer) FederateBundle(peer, domain string, version uint64) (PeerBundleView, error) {
	if peer == "" || domain == "" || version == 0 {
		return PeerBundleView{}, ErrInvalidArgument
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, exists := i.domainIndex[domain]; !exists {
		return PeerBundleView{}, ErrDomainUnknown
	}
	if existing, exists := i.peers[peer]; exists {
		if existing.State == PeerWithdrawn {
			return existing, ErrPeerWithdrawn
		}
		return existing, ErrPeerExists
	}
	view := PeerBundleView{
		Peer:          peer,
		Domain:        domain,
		BundleVersion: version,
		State:         PeerFederated,
	}
	i.peers[peer] = view
	return view, nil
}

// PeerBundle returns the public view of one federated peer.
func (i *SVIDLineageIssuer) PeerBundle(peer string) (PeerBundleView, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	view, exists := i.peers[peer]
	return view, exists
}

// WithdrawPeer withdraws one federated peer.
func (i *SVIDLineageIssuer) WithdrawPeer(peer string) (PeerBundleView, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	view, exists := i.peers[peer]
	if !exists {
		return PeerBundleView{}, ErrPeerUnknown
	}
	if view.State == PeerWithdrawn {
		return view, ErrPeerWithdrawn
	}
	view.State = PeerWithdrawn
	i.peers[peer] = view
	return view, nil
}

// AdvanceLease moves the logical clock forward and expires due evidence and
// current identity documents. It returns how many records newly expired.
func (i *SVIDLineageIssuer) AdvanceLease(ticks int) (int, error) {
	if ticks < 0 {
		return 0, ErrInvalidArgument
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.clock += ticks
	expired := 0
	for position := 0; position < i.evidences.len(); position++ {
		evidence := i.evidences.at(uint32(position))
		if evidence.state == EvidenceAttested && i.clock >= evidence.expires {
			evidence.state = EvidenceExpired
			expired++
		}
	}
	for position := 0; position < i.svids.len(); position++ {
		document := i.svids.at(uint32(position))
		if document.state == SVIDCurrent && i.clock >= document.expires {
			document.state = SVIDExpired
			expired++
		}
	}
	return expired, nil
}

// DomainCount reports how many trust domains are open.
func (i *SVIDLineageIssuer) DomainCount() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	count := 0
	for _, domain := range i.domains {
		if domain.view.State == DomainOpen {
			count++
		}
	}
	return count
}

// SVIDCount reports how many identity documents are held.
func (i *SVIDLineageIssuer) SVIDCount() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.svids.len()
}

// lineageState is the internal form sealed inside the opaque exported state.
// It carries consumed evidence, lineage links, bundle versions and expiry ticks
// so an imported issuer resumes at the same accounting point.
type lineageState struct {
	Limits          IssuanceLimits
	Seq             uint64
	Clock           int
	Domains         []DomainView
	Evidence        []EvidenceView
	SVIDs           []SVIDView
	Peers           []PeerBundleView
	EvidenceExpires []int
	EvidenceTTL     []int
	SVIDExpires     []int
	SVIDTTL         []int
}

// marshalLineageState encodes the payload that ExportState seals into its
// opaque envelope.
func marshalLineageState(state lineageState) ([]byte, error) {
	return json.Marshal(state)
}

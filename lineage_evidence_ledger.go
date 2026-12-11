package task

import "encoding/json"

// RevokeSVID revokes one identity document. Descendants of the document are
// revoked by RevokeLineage, not by this single-document operation.
func (i *SVIDLineageIssuer) RevokeSVID(svidID string) (SVIDView, error) {
	return SVIDView{}, errNotImplemented
}

// RevokeLineage revokes every document in the lineage of the given document and
// returns how many documents were revoked.
func (i *SVIDLineageIssuer) RevokeLineage(svidID string) (int, error) {
	return 0, errNotImplemented
}

// FederateBundle records the bundle version one trust domain has published to a
// peer.
func (i *SVIDLineageIssuer) FederateBundle(peer, domain string, version uint64) (PeerBundleView, error) {
	return PeerBundleView{}, errNotImplemented
}

// PeerBundle returns the public view of one federated peer.
func (i *SVIDLineageIssuer) PeerBundle(peer string) (PeerBundleView, bool) {
	return PeerBundleView{}, false
}

// WithdrawPeer withdraws one federated peer.
func (i *SVIDLineageIssuer) WithdrawPeer(peer string) (PeerBundleView, error) {
	return PeerBundleView{}, errNotImplemented
}

// AdvanceLease moves the logical clock forward and expires due evidence and
// identity documents. It returns how many records expired.
func (i *SVIDLineageIssuer) AdvanceLease(ticks int) (int, error) {
	return 0, errNotImplemented
}

// DomainCount reports how many trust domains are open.
func (i *SVIDLineageIssuer) DomainCount() int {
	return 0
}

// SVIDCount reports how many identity documents are held.
func (i *SVIDLineageIssuer) SVIDCount() int {
	return 0
}

// ExportState exports domains, evidence, lineages, peers and the logical clock
// as an opaque byte string. The encoding is not part of the API contract.
func (i *SVIDLineageIssuer) ExportState() ([]byte, error) {
	return nil, errNotImplemented
}

// ImportState replaces the whole issuer state with an exported state after
// validating the complete payload. A malformed payload leaves the issuer
// untouched.
func (i *SVIDLineageIssuer) ImportState(data []byte) error {
	return errNotImplemented
}

// lineageState is the internal form sealed inside the opaque exported state. It
// carries consumed evidence, lineage links, bundle versions and expiry ticks so
// an imported issuer resumes at the same accounting point.
type lineageState struct {
	Limits   IssuanceLimits
	Seq      uint64
	Clock    int
	Domains  []DomainView
	Evidence []EvidenceView
	SVIDs    []SVIDView
	Peers    []PeerBundleView
}

// marshalLineageState encodes the payload that ExportState seals into its
// opaque envelope.
func marshalLineageState(state lineageState) ([]byte, error) {
	return json.Marshal(state)
}

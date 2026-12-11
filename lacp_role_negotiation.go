package task

import "encoding/json"

// Negotiate exchanges one partner view with a member port. A matching partner
// key moves the member to synced; a mismatching key moves it to standby.
func (a *LacpAggregator) Negotiate(portID string, partner PartnerInfo) (MemberView, error) {
	return MemberView{}, errNotImplemented
}

// StartCollecting moves one synchronized member into the collecting state.
func (a *LacpAggregator) StartCollecting(portID string) (MemberView, error) {
	return MemberView{}, errNotImplemented
}

// StartDistributing moves one collecting member into the distributing state.
// Every member of the bundle must already be collecting or distributing.
func (a *LacpAggregator) StartDistributing(portID string) (MemberView, error) {
	return MemberView{}, errNotImplemented
}

// AdvanceClock moves the aggregation clock forward and expires every member
// whose synchronization window has elapsed.
func (a *LacpAggregator) AdvanceClock(nowMicros int64) (ExpireResult, error) {
	return ExpireResult{}, errNotImplemented
}

// ExportState seals bundles, members, generations, timers and counters into an
// opaque byte string. The encoding is not part of the API contract.
func (a *LacpAggregator) ExportState() ([]byte, error) {
	return nil, errNotImplemented
}

// ImportState replaces the whole aggregator state with an export after
// validating the complete payload. A malformed payload leaves the aggregator
// untouched.
func (a *LacpAggregator) ImportState(data []byte) error {
	return errNotImplemented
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

// marshalLacpExport encodes the payload that ExportState seals into its opaque
// envelope.
func marshalLacpExport(exp lacpExport) ([]byte, error) {
	return json.Marshal(exp)
}

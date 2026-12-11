package task

import "encoding/json"

// FileFinding anchors one vulnerable symbol to a registered module.
func (r *ReachAdjudicator) FileFinding(finding FindingView) (FindingView, error) {
	return FindingView{}, errNotImplemented
}

// RetractFinding retires one finding. Retracted finding identifiers stay taken.
func (r *ReachAdjudicator) RetractFinding(findingID string) error {
	return errNotImplemented
}

// FindingAt returns one finding by identifier.
func (r *ReachAdjudicator) FindingAt(findingID string) (FindingView, bool) {
	return FindingView{}, false
}

// PinRoot pins one build root at a module entry symbol.
func (r *ReachAdjudicator) PinRoot(root, module, entry string) (RootView, error) {
	return RootView{}, errNotImplemented
}

// UnpinRoot drops one pinned build root.
func (r *ReachAdjudicator) UnpinRoot(root string) error {
	return errNotImplemented
}

// RootAt returns one pinned build root.
func (r *ReachAdjudicator) RootAt(root string) (RootView, bool) {
	return RootView{}, false
}

// GrantWaiver accepts one finding for one root until the expiry epoch. Only an
// active waiver makes a reachable finding non-blocking.
func (r *ReachAdjudicator) GrantWaiver(root, findingID string, expiryEpoch int) (WaiverView, error) {
	return WaiverView{}, errNotImplemented
}

// RevokeWaiver withdraws one accepted risk waiver.
func (r *ReachAdjudicator) RevokeWaiver(root, findingID string) error {
	return errNotImplemented
}

// WaiverAt returns one waiver by root and finding.
func (r *ReachAdjudicator) WaiverAt(root, findingID string) (WaiverView, bool) {
	return WaiverView{}, false
}

// Adjudicate decides whether the pinned root reaches a vulnerable module under
// the current epoch and waiver generation.
func (r *ReachAdjudicator) Adjudicate(root string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// VerdictOf returns the sealed verdict of one root.
func (r *ReachAdjudicator) VerdictOf(root string) (Verdict, bool) {
	return Verdict{}, false
}

// ExportLedger exports the graph, findings, roots, waivers, verdicts, epoch and
// counters as an opaque byte string.
func (r *ReachAdjudicator) ExportLedger() ([]byte, error) {
	return nil, errNotImplemented
}

// LoadLedger replaces the whole adjudicator state with a ledger after
// validating the complete payload. A malformed ledger leaves the state
// untouched.
func (r *ReachAdjudicator) LoadLedger(data []byte) error {
	return errNotImplemented
}

// reachLedger is the internal form sealed inside the opaque ledger envelope.
// It carries the epoch, the waiver generation and the per-waiver expiry so a
// restored adjudicator resumes at the same accounting point.
type reachLedger struct {
	Limits    ReachLimits
	Epoch     int
	WaiverGen uint64
	Seq       uint64
	Modules   []ModuleView
	Edges     []CallEdge
	Findings  []FindingView
	Roots     []RootView
	Waivers   []WaiverView
	Verdicts  []Verdict
}

// marshalReachLedger encodes the payload that ExportLedger seals into its
// opaque envelope.
func marshalReachLedger(ledger reachLedger) ([]byte, error) {
	return json.Marshal(ledger)
}

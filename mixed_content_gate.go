package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering documents, classifying subresources and
// judging mixed content requests.
var (
	ErrInvalidConfig     = errors.New("invalid gate configuration")
	ErrInvalidRequest    = errors.New("invalid mixed content request")
	ErrDocExists         = errors.New("document already registered")
	ErrDocUnknown        = errors.New("document not registered")
	ErrDocClosed         = errors.New("document already closed")
	ErrDocBudget         = errors.New("document budget exhausted")
	ErrSubresourceBudget = errors.New("subresource budget exhausted")
	ErrUpgradeBudget     = errors.New("upgrade budget exhausted")
	ErrRedirectBudget    = errors.New("redirect budget exhausted")
	ErrActiveContent     = errors.New("active content blocked")
	ErrUpgradeFailed     = errors.New("upgrade failed")
	ErrPolicyEmpty       = errors.New("policy has no classified kinds")
	ErrBadSnapshot       = errors.New("malformed mixed content snapshot")
)

// ResourceKind is the target category of one subresource.
type ResourceKind string

const (
	KindScript ResourceKind = "script"
	KindStyle  ResourceKind = "style"
	KindFrame  ResourceKind = "frame"
	KindImage  ResourceKind = "image"
	KindAudio  ResourceKind = "audio"
	KindVideo  ResourceKind = "video"
)

// GateConfig carries the per document budgets and the default report mode.
type GateConfig struct {
	MaxDocuments    int
	MaxSubresources int
	MaxUpgrades     int
	MaxRedirects    int
	ReportOnly      bool
}

// PolicyRules tells the gate which kinds are active content and which kinds
// may be upgraded to a secure scheme.
type PolicyRules struct {
	Active     []ResourceKind
	Upgradable []ResourceKind
}

// SubresourceRequest is one subresource load issued by a document.
type SubresourceRequest struct {
	DocID            string
	URL              string
	Kind             ResourceKind
	UpgradeSupported bool
	Redirects        []string
}

// LoadResult is the gate verdict for one subresource request.
type LoadResult struct {
	DocID     string
	URL       string
	FinalURL  string
	Kind      ResourceKind
	Upgraded  bool
	Blocked   bool
	Allowed   bool
	Reason    string
	PolicyGen string
}

// SubresourceDecision is the stored verdict of one subresource.
type SubresourceDecision struct {
	URL       string
	FinalURL  string
	Kind      ResourceKind
	Upgraded  bool
	Blocked   bool
	Allowed   bool
	Reason    string
	Violation bool
}

// Violation records one blocked load without changing the allow verdict when
// the gate runs in report only mode.
type Violation struct {
	DocID  string
	URL    string
	Kind   ResourceKind
	Reason string
}

// MixedContentStats reports the accumulated counters of the gate.
type MixedContentStats struct {
	Documents    int
	Subresources int
	Upgraded     int
	Blocked      int
	Allowed      int
	Violations   int
	Redirects    int
	Closed       int
}

// MixedContentGate owns the document policies, the recorded decisions and the
// violation report.
type MixedContentGate struct {
	cfg GateConfig
	mu  sync.Mutex
}

// NewMixedContentGate builds an empty gate with the given budgets.
func NewMixedContentGate(cfg GateConfig) *MixedContentGate {
	return &MixedContentGate{cfg: cfg}
}

// Config returns the budgets the gate was built with.
func (g *MixedContentGate) Config() GateConfig {
	return g.cfg
}

// ApplyPolicy publishes a classification policy and returns its generation.
func (g *MixedContentGate) ApplyPolicy(rules PolicyRules) (string, error) {
	return "", errNotImplemented
}

// PolicyGeneration returns the generation bound to new documents.
func (g *MixedContentGate) PolicyGeneration() string {
	return ""
}

// SetReportOnly switches the violation report mode without changing decisions.
func (g *MixedContentGate) SetReportOnly(on bool) error {
	return errNotImplemented
}

// BeginDocument registers a secure top level document and binds the current
// policy generation to it.
func (g *MixedContentGate) BeginDocument(docID, origin string) (string, error) {
	return "", errNotImplemented
}

// CloseDocument closes one document and rejects further loads.
func (g *MixedContentGate) CloseDocument(docID string) error {
	return errNotImplemented
}

// Load classifies one subresource and decides whether it is blocked, upgraded
// or allowed.
func (g *MixedContentGate) Load(req SubresourceRequest) (LoadResult, error) {
	return LoadResult{}, errNotImplemented
}

// DecisionOf returns the stored decision for one subresource URL.
func (g *MixedContentGate) DecisionOf(docID, url string) (SubresourceDecision, bool) {
	return SubresourceDecision{}, false
}

// Decisions returns every stored decision of one document in load order.
func (g *MixedContentGate) Decisions(docID string) []SubresourceDecision {
	return nil
}

// Violations returns every recorded violation in recording order.
func (g *MixedContentGate) Violations() []Violation {
	return nil
}

// Stats reports the accumulated counters.
func (g *MixedContentGate) Stats() MixedContentStats {
	return MixedContentStats{}
}

// Snapshot exports the documents, the policies and the recorded decisions.
func (g *MixedContentGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *MixedContentGate) Restore(data []byte) error {
	return errNotImplemented
}

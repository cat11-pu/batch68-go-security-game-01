package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while starting a document load, judging subresources and
// restoring an isolation snapshot.
var (
	ErrInvalidConfig     = errors.New("invalid isolation config")
	ErrBadDocument       = errors.New("bad document")
	ErrDuplicateDocument = errors.New("duplicate document")
	ErrUnknownDocument   = errors.New("unknown document")
	ErrAlreadyCommitted  = errors.New("document already committed")
	ErrSubresourceBudget = errors.New("subresource budget exceeded")
	ErrBadSnapshot       = errors.New("malformed isolation snapshot")
)

// IsolationConfig carries the hard limits of one isolation engine.
type IsolationConfig struct {
	MaxSubresources int
	MaxPolicies     int
	MaxReports      int
}

// Header is one response header of a document load.
type Header struct {
	Name  string
	Value string
}

// DocSpec describes one document load.
type DocSpec struct {
	TopOrigin    string
	OpenerOrigin string
	OpenerDocID  string
	IsPopup      bool
	Headers      []Header
}

// PolicyView is the parsed policy state of one document load.
type PolicyView struct {
	DocID              string
	OpenerPolicy       string
	EmbedderPolicy     string
	OpenerReportOnly   string
	EmbedderReportOnly string
	GroupID            string
}

// IsolationDecision is the frozen isolation conclusion of one document.
type IsolationDecision struct {
	DocID          string
	TopOrigin      string
	OpenerPolicy   string
	EmbedderPolicy string
	Isolated       bool
	ContextGroup   string
	Reason         string
	ReportOnly     bool
}

// Subresource describes one embedded resource of one document load.
type Subresource struct {
	URL    string
	Origin string
	CORP   string
	CORS   bool
}

// SubresourceVerdict is the outcome for one embedded subresource.
type SubresourceVerdict struct {
	URL     string
	Origin  string
	Allowed bool
	Reason  string
}

// Report is one violation record.
type Report struct {
	Seq    int
	DocID  string
	Kind   string
	Detail string
}

// DocumentState is the observable state of one document load.
type DocumentState struct {
	DocID        string
	Decision     IsolationDecision
	Subresources []SubresourceVerdict
	Committed    bool
}

// CoopCoepIsolation owns the document table, the browsing context groups and
// the violation records.
type CoopCoepIsolation struct {
	mu  sync.Mutex
	cfg IsolationConfig
}

// NewCoopCoepIsolation validates the limits and builds an empty engine.
func NewCoopCoepIsolation(cfg IsolationConfig) (*CoopCoepIsolation, error) {
	return &CoopCoepIsolation{cfg: cfg}, nil
}

// Config returns the limits the engine was built with.
func (c *CoopCoepIsolation) Config() IsolationConfig {
	return c.cfg
}

// Begin starts one document load and parses its response headers.
func (c *CoopCoepIsolation) Begin(id string, spec DocSpec) (PolicyView, error) {
	return PolicyView{}, errNotImplemented
}

// AddSubresource judges one embedded subresource of one document.
func (c *CoopCoepIsolation) AddSubresource(id string, r Subresource) (SubresourceVerdict, error) {
	return SubresourceVerdict{}, errNotImplemented
}

// Commit freezes the isolation conclusion of one document.
func (c *CoopCoepIsolation) Commit(id string) (IsolationDecision, error) {
	return IsolationDecision{}, errNotImplemented
}

// OpenPopup starts one popup document opened by an existing document.
func (c *CoopCoepIsolation) OpenPopup(parentID string, childID string, spec DocSpec) (IsolationDecision, error) {
	return IsolationDecision{}, errNotImplemented
}

// Document returns the state of one document.
func (c *CoopCoepIsolation) Document(id string) (DocumentState, bool) {
	return DocumentState{}, false
}

// Documents returns every document in load order.
func (c *CoopCoepIsolation) Documents() []DocumentState {
	return nil
}

// Group returns the document IDs of one browsing context group in load order.
func (c *CoopCoepIsolation) Group(id string) []string {
	return nil
}

// Reports returns the violation records in sequence order.
func (c *CoopCoepIsolation) Reports() []Report {
	return nil
}

// Snapshot exports the document table, the groups and the violation records.
func (c *CoopCoepIsolation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole isolation state from a snapshot.
func (c *CoopCoepIsolation) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops every document, group and violation record.
func (c *CoopCoepIsolation) Reset() {
}

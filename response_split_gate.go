package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while validating header fields, rebuilding header blocks
// and sending results.
var (
	ErrBadConfig       = errors.New("invalid split configuration")
	ErrInvalidRequest  = errors.New("invalid header request")
	ErrUnknownResponse = errors.New("response not registered")
	ErrResponseClosed  = errors.New("response already closed")
	ErrResponseExists  = errors.New("response already registered")
	ErrBadFieldName    = errors.New("invalid header field name")
	ErrBadFieldValue   = errors.New("invalid header field value")
	ErrFieldBudget     = errors.New("header field budget exhausted")
	ErrHeaderBudget    = errors.New("header block budget exhausted")
	ErrNotSendable     = errors.New("response is not sendable")
	ErrRewriteBudget   = errors.New("proxy rewrite budget exhausted")
	ErrBadSnapshot     = errors.New("malformed header snapshot")
)

// HeaderField is one name and value pair of a result header block.
type HeaderField struct {
	Name  string
	Value string
}

// SplitConfig carries the field, name, value and header byte budgets.
type SplitConfig struct {
	MaxFields      int
	MaxNameBytes   int
	MaxValueBytes  int
	MaxHeaderBytes int
	MaxRewrites    int
}

// HeaderBlock is the validated and rebuilt form of one response head.
type HeaderBlock struct {
	ID         string
	StatusLine string
	Fields     []HeaderField
	RawDigest  string
	Rewritten  bool
	Sendable   bool
}

// SplitStats reports the accumulated counters of the gate.
type SplitStats struct {
	Responses     int
	Sent          int
	Rejected      int
	NameRejects   int
	ValueRejects  int
	Folded        int
	Duplicates    int
	Rewrites      int
	BudgetRejects int
}

// ResponseSplitGate owns the registered responses and the rebuilt header
// blocks used for sending.
type ResponseSplitGate struct {
	cfg SplitConfig
	mu  sync.Mutex
}

// NewResponseSplitGate builds an empty gate with the given budgets.
func NewResponseSplitGate(cfg SplitConfig) *ResponseSplitGate {
	return &ResponseSplitGate{cfg: cfg}
}

// Config returns the budgets the gate was built with.
func (g *ResponseSplitGate) Config() SplitConfig {
	return g.cfg
}

// Register validates one response head and stores its rebuilt header block.
func (g *ResponseSplitGate) Register(id, statusLine string, fields []HeaderField) error {
	return errNotImplemented
}

// ValidateFieldName checks one field name against the token alphabet.
func (g *ResponseSplitGate) ValidateFieldName(name string) error {
	return errNotImplemented
}

// ValidateFieldValue checks one field value for control characters and bare
// line boundaries.
func (g *ResponseSplitGate) ValidateFieldValue(value string) error {
	return errNotImplemented
}

// NormalizeFolded collapses folded continuation lines into single spaces.
func (g *ResponseSplitGate) NormalizeFolded(value string) (string, error) {
	return "", errNotImplemented
}

// FieldValues returns the values of one field in declaration order.
func (g *ResponseSplitGate) FieldValues(id, name string) ([]string, error) {
	return nil, errNotImplemented
}

// MergedFields returns the rebuilt field list after duplicate merging.
func (g *ResponseSplitGate) MergedFields(id string) ([]HeaderField, error) {
	return nil, errNotImplemented
}

// RewriteThroughProxy rebuilds the header block from parsed fields instead of
// passing the original bytes through.
func (g *ResponseSplitGate) RewriteThroughProxy(id string) (HeaderBlock, error) {
	return HeaderBlock{}, errNotImplemented
}

// Send returns the bytes of the rebuilt header block.
func (g *ResponseSplitGate) Send(id string) ([]byte, error) {
	return nil, errNotImplemented
}

// Close removes one response from the gate.
func (g *ResponseSplitGate) Close(id string) error {
	return errNotImplemented
}

// BlockOf returns the stored header block of one response.
func (g *ResponseSplitGate) BlockOf(id string) (HeaderBlock, bool) {
	return HeaderBlock{}, false
}

// Stats reports the accumulated counters.
func (g *ResponseSplitGate) Stats() SplitStats {
	return SplitStats{}
}

// Snapshot exports the registered responses and their rebuilt blocks.
func (g *ResponseSplitGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *ResponseSplitGate) Restore(data []byte) error {
	return errNotImplemented
}

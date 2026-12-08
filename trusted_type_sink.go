package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering policies, creating trusted values and
// restoring a policy snapshot.
var (
	ErrInvalidConfig      = errors.New("invalid sink config")
	ErrBadPolicy          = errors.New("bad policy")
	ErrDuplicatePolicy    = errors.New("duplicate policy")
	ErrPolicyBudget       = errors.New("policy budget exceeded")
	ErrUnknownPolicy      = errors.New("unknown policy")
	ErrBadType            = errors.New("bad trusted type")
	ErrUnknownType        = errors.New("unknown trusted type")
	ErrValueTooLong       = errors.New("trusted value too long")
	ErrUnknownSink        = errors.New("unknown sink")
	ErrGenerationMismatch = errors.New("policy generation mismatch")
	ErrBadSnapshot        = errors.New("malformed sink snapshot")
)

// SinkConfig carries the hard limits and the current policy generation.
type SinkConfig struct {
	MaxPolicies   int
	MaxValueLen   int
	MaxReportRate int
	Generation    int
	Window        string
}

// PolicySpec is one registered trusted type policy.
type PolicySpec struct {
	Name                string
	Outputs             []string
	IsDefault           bool
	AllowStringFallback bool
}

// TTValue is one immutable value created by a policy.
type TTValue struct {
	Policy       string
	Type         string
	Generation   int
	OriginWindow string
	Payload      string
}

// SinkVerdict is the outcome of one sink check.
type SinkVerdict struct {
	Sink       string
	Type       string
	Allowed    bool
	Reason     string
	Policy     string
	Generation int
}

// Violation is one blocked sink check record.
type Violation struct {
	Seq    int
	Policy string
	Sink   string
	Type   string
	Reason string
}

// SinkStats reports the accumulated counters of one sink engine.
type SinkStats struct {
	Policies int
	Values   int
	Allowed  int
	Blocked  int
	Reported int
	Dropped  int
}

// TrustedTypeSink owns the policy table, the default policy, the created
// values and the violation records.
type TrustedTypeSink struct {
	mu  sync.Mutex
	cfg SinkConfig
}

// NewTrustedTypeSink validates the limits and builds an empty sink engine.
func NewTrustedTypeSink(cfg SinkConfig) (*TrustedTypeSink, error) {
	return &TrustedTypeSink{cfg: cfg}, nil
}

// Config returns the configuration the engine was built with.
func (s *TrustedTypeSink) Config() SinkConfig {
	return s.cfg
}

// RegisterPolicy installs one trusted type policy.
func (s *TrustedTypeSink) RegisterPolicy(p PolicySpec) error {
	return errNotImplemented
}

// SetDefaultPolicy marks one registered policy as the default policy.
func (s *TrustedTypeSink) SetDefaultPolicy(name string) error {
	return errNotImplemented
}

// Policy returns one registered policy.
func (s *TrustedTypeSink) Policy(name string) (PolicySpec, bool) {
	return PolicySpec{}, false
}

// Policies returns every registered policy sorted by name.
func (s *TrustedTypeSink) Policies() []PolicySpec {
	return nil
}

// CreateValue creates one immutable trusted value with the given policy.
func (s *TrustedTypeSink) CreateValue(policy string, typ string, payload string) (TTValue, error) {
	return TTValue{}, errNotImplemented
}

// CheckSink judges one trusted value against one dangerous sink.
func (s *TrustedTypeSink) CheckSink(sink string, typ string, v TTValue) (SinkVerdict, error) {
	return SinkVerdict{}, errNotImplemented
}

// CheckString judges one raw string against one dangerous sink.
func (s *TrustedTypeSink) CheckString(sink string, typ string, raw string) (SinkVerdict, error) {
	return SinkVerdict{}, errNotImplemented
}

// Values returns every created value in creation order.
func (s *TrustedTypeSink) Values() []TTValue {
	return nil
}

// Violations returns every violation record in sequence order.
func (s *TrustedTypeSink) Violations() []Violation {
	return nil
}

// Stats reports the accumulated counters.
func (s *TrustedTypeSink) Stats() SinkStats {
	return SinkStats{}
}

// Snapshot exports the policy table, the values, the violations and the
// counters.
func (s *TrustedTypeSink) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sink state from a snapshot.
func (s *TrustedTypeSink) Restore(data []byte) error {
	return errNotImplemented
}

// Reset drops every policy, value and violation record.
func (s *TrustedTypeSink) Reset() {
}

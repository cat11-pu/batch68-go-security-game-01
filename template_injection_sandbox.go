package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Errors surfaced while compiling and evaluating sandboxed templates.
var (
	ErrInvalidConfig    = errors.New("invalid sandbox config")
	ErrInputTooLarge    = errors.New("template exceeds input limit")
	ErrBadTemplate      = errors.New("malformed template")
	ErrBadExpression    = errors.New("malformed expression")
	ErrEscapeAttempt    = errors.New("reflection or method call escape attempt")
	ErrCapabilityDenied = errors.New("capability denied by allowlist")
	ErrDepthBudget      = errors.New("expression depth budget exceeded")
	ErrNodeBudget       = errors.New("evaluation node budget exceeded")
	ErrOutputBudget     = errors.New("output budget exceeded")
	ErrBadContext       = errors.New("unknown escaping context")
	ErrOutOfRange       = errors.New("index or key out of range")
	ErrUnknownValue     = errors.New("path is not resolvable")
	ErrTimeout          = errors.New("evaluation deadline exceeded")
	ErrCanceled         = errors.New("evaluation canceled")
	ErrBadSnapshot      = errors.New("malformed sandbox snapshot")
)

// Default bounds applied to fields left at their zero value.
const (
	DefaultMaxTemplateBytes = 2048
	DefaultMaxDepth         = 8
	DefaultMaxNodes         = 256
	DefaultMaxOutputBytes   = 4096
	DefaultTimeout          = 50 * time.Millisecond
	maxRetainedTraces       = 4096
)

// DefaultCapabilities is the capability allowlist of a sandbox built with an
// empty configuration.
var DefaultCapabilities = []string{"upper", "lower", "trim", "len"}

// SandboxConfig bounds template size, expression shape, output and run time.
type SandboxConfig struct {
	MaxTemplateBytes int
	MaxDepth         int
	MaxNodes         int
	MaxOutputBytes   int
	Timeout          time.Duration
	Capabilities     []string
}

// ValueKind classifies one sandbox data value.
type ValueKind int

// Value kinds accepted by the sandbox evaluator.
const (
	ValueNull ValueKind = iota
	ValueString
	ValueNumber
	ValueBool
	ValueList
)

// Value is one immutable value exposed to a template expression.
type Value struct {
	Kind ValueKind
	Str  string
	Num  float64
	Bool bool
	List []Value
}

// ExprKind classifies one parsed expression node.
type ExprKind int

// Expression node kinds understood by the sandbox parser.
const (
	ExprLiteral ExprKind = iota
	ExprPath
	ExprCall
	ExprPipe
	ExprIndex
)

// Expression is one parsed expression tree node.
type Expression struct {
	Kind    ExprKind
	Text    string
	Name    string
	Args    []Expression
	Left    *Expression
	Right   *Expression
	literal Value
}

// EscapeContext names the output context used when emitting a value.
type EscapeContext int

// Escaping contexts supported by the renderer.
const (
	EscapeHTML EscapeContext = iota
	EscapeAttr
	EscapeJS
	EscapeURL
	EscapeText
)

// Segment is one literal or expression piece of a compiled template.
type Segment struct {
	Literal string
	Expr    Expression
	Context EscapeContext
}

// Template is one compiled template plus its static shape counters.
type Template struct {
	Source   string
	Segments []Segment
	Nodes    int
	Depth    int
}

// EvalResult is the successful outcome of one sandboxed evaluation.
type EvalResult struct {
	Output          string
	Nodes           int
	Depth           int
	CapabilityCalls int
	EscapedValues   int
	Elapsed         time.Duration
}

// SandboxState is the lifecycle state of one evaluation.
type SandboxState int

// Evaluation lifecycle states.
const (
	StateIdle SandboxState = iota
	StateCompiled
	StateEvaluating
	StateSucceeded
	StateRejected
	StateCanceled
	StateTimedOut
)

func (state SandboxState) String() string {
	switch state {
	case StateIdle:
		return "idle"
	case StateCompiled:
		return "compiled"
	case StateEvaluating:
		return "evaluating"
	case StateSucceeded:
		return "succeeded"
	case StateRejected:
		return "rejected"
	case StateCanceled:
		return "canceled"
	case StateTimedOut:
		return "timed_out"
	default:
		return "unknown"
	}
}

// EvalTrace records one evaluation attempt for later inspection.
type EvalTrace struct {
	Seq             int
	State           SandboxState
	Nodes           int
	Depth           int
	CapabilityCalls int
	OutputBytes     int
	Elapsed         time.Duration
	Reason          string
}

// SandboxStats reports evaluation, rejection and budget counters.
type SandboxStats struct {
	Compiled         int
	Evaluations      int
	Succeeded        int
	Rejected         int
	EscapeBlocked    int
	CapabilityDenied int
	BudgetExhausted  int
	Timeouts         int
	Canceled         int
	ParseErrors      int
	NodesVisited     int
	MaxDepthSeen     int
	OutputBytes      int
}

type sandboxError struct {
	sentinel error
	detail   string
}

func (e *sandboxError) Error() string {
	return e.sentinel.Error() + ": " + e.detail
}

func (e *sandboxError) Unwrap() error {
	return e.sentinel
}

func sandboxFail(sentinel error, format string, args ...any) error {
	return &sandboxError{sentinel: sentinel, detail: fmt.Sprintf(format, args...)}
}

type evaluationCounters struct {
	Nodes           int
	Depth           int
	CapabilityCalls int
	EscapedValues   int
	OutputBytes     int
}

type evaluationReport struct {
	output   string
	counters evaluationCounters
}

// TemplateInjectionSandbox compiles template expressions and evaluates them
// under a capability allowlist, escaping contexts and resource budgets.
type TemplateInjectionSandbox struct {
	cfg       SandboxConfig
	mu        sync.Mutex
	caps      map[string]struct{}
	capOrder  []string
	stats     SandboxStats
	traces    []EvalTrace
	state     SandboxState
	traceSeq  int
	configErr error
}

// NewTemplateInjectionSandbox builds an empty sandbox with normalized bounds.
func NewTemplateInjectionSandbox(cfg SandboxConfig) *TemplateInjectionSandbox {
	normalized, configErr := normalizeSandboxConfig(cfg)
	sandbox := &TemplateInjectionSandbox{
		cfg:       normalized,
		caps:      make(map[string]struct{}),
		configErr: configErr,
	}
	for _, name := range normalized.Capabilities {
		canonical, _ := canonicalCapabilityName(name)
		sandbox.caps[canonical] = struct{}{}
		sandbox.capOrder = append(sandbox.capOrder, canonical)
	}
	return sandbox
}

// Config returns the normalized bounds of the sandbox.
func (s *TemplateInjectionSandbox) Config() SandboxConfig {
	cfg := s.cfg
	cfg.Capabilities = append([]string(nil), s.cfg.Capabilities...)
	return cfg
}

// Capabilities returns the normalized, deduplicated capability allowlist.
func (s *TemplateInjectionSandbox) Capabilities() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.capOrder...)
}

// AllowCapability adds one safe capability name to the allowlist.
func (s *TemplateInjectionSandbox) AllowCapability(name string) error {
	canonical, valid := canonicalCapabilityName(name)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configErr != nil {
		return s.configErr
	}
	if !valid {
		s.stats.CapabilityDenied++
		return sandboxFail(ErrCapabilityDenied, "capability name %q is not a safe normalized identifier", name)
	}
	if _, exists := s.caps[canonical]; exists {
		return nil
	}
	s.caps[canonical] = struct{}{}
	s.capOrder = append(s.capOrder, canonical)
	return nil
}

// ParseExpression parses one standalone expression under the sandbox grammar.
func (s *TemplateInjectionSandbox) ParseExpression(expr string) (Expression, error) {
	if s.configErr != nil {
		return Expression{}, s.configErr
	}
	caps := s.capabilitySnapshot()
	parsed, err := parseActionContent(expr, s.cfg, caps)
	s.accountCompile(err)
	if err != nil {
		return Expression{}, err
	}
	return parsed, nil
}

// Compile parses a template source into segments and expression trees.
func (s *TemplateInjectionSandbox) Compile(source string) (Template, error) {
	if s.configErr != nil {
		return Template{}, s.configErr
	}
	caps := s.capabilitySnapshot()
	tmpl, err := parseTemplateSource(source, s.cfg, caps)
	s.accountCompile(err)
	return tmpl, err
}

// Evaluate renders a compiled template against immutable sandbox data.
func (s *TemplateInjectionSandbox) Evaluate(ctx context.Context, tmpl Template, data map[string]Value) (EvalResult, error) {
	started := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	if s.configErr != nil {
		err := s.configErr
		s.commitEvaluation(started, evaluationCounters{}, err)
		return EvalResult{}, err
	}
	caps := s.capabilitySnapshot()
	evalCtx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()

	report, err := executeTemplate(evalCtx, tmpl, data, s.cfg, caps)
	if err != nil {
		s.commitEvaluation(started, report.counters, err)
		return EvalResult{}, err
	}
	result := EvalResult{
		Output:          report.output,
		Nodes:           report.counters.Nodes,
		Depth:           report.counters.Depth,
		CapabilityCalls: report.counters.CapabilityCalls,
		EscapedValues:   report.counters.EscapedValues,
		Elapsed:         time.Since(started),
	}
	s.commitEvaluation(started, report.counters, nil)
	return result, nil
}

// Render compiles and evaluates one template source in a single call.
func (s *TemplateInjectionSandbox) Render(ctx context.Context, source string, data map[string]Value) (string, error) {
	started := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	if s.configErr != nil {
		err := s.configErr
		s.commitEvaluation(started, evaluationCounters{}, err)
		return "", err
	}
	caps := s.capabilitySnapshot()
	evalCtx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()

	tmpl, err := parseTemplateSource(source, s.cfg, caps)
	if err != nil {
		s.commitEvaluation(started, evaluationCounters{}, err)
		return "", err
	}
	report, err := executeTemplate(evalCtx, tmpl, data, s.cfg, caps)
	if err != nil {
		s.commitEvaluation(started, report.counters, err)
		return "", err
	}
	s.commitEvaluation(started, report.counters, nil)
	return report.output, nil
}

// Escape encodes text for one named output context.
func (s *TemplateInjectionSandbox) Escape(text string, escapeContext string) (string, error) {
	ctx, err := parseEscapeContext(escapeContext)
	if err != nil {
		return "", err
	}
	return escapeForContext(text, ctx), nil
}

// Stats reports evaluation, rejection and budget counters.
func (s *TemplateInjectionSandbox) Stats() SandboxStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Traces returns a copy of the evaluation trace in completion order.
func (s *TemplateInjectionSandbox) Traces() []EvalTrace {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]EvalTrace(nil), s.traces...)
}

type snapshotPayload struct {
	Version      int          `json:"version"`
	Sequence     int          `json:"sequence"`
	Stats        SandboxStats `json:"stats"`
	Traces       []EvalTrace  `json:"traces"`
	Capabilities []string     `json:"capabilities"`
}

// Snapshot exports counters and traces for later restore.
func (s *TemplateInjectionSandbox) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	payload := snapshotPayload{
		Version:      1,
		Sequence:     s.traceSeq,
		Stats:        s.stats,
		Traces:       append([]EvalTrace(nil), s.traces...),
		Capabilities: append([]string(nil), s.capOrder...),
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, sandboxFail(ErrBadSnapshot, "encode snapshot: %v", err)
	}
	return data, nil
}

// Restore replaces counters and traces from a snapshot.
func (s *TemplateInjectionSandbox) Restore(data []byte) error {
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil || payload.Version != 1 {
		return sandboxFail(ErrBadSnapshot, "snapshot is not a valid template sandbox snapshot")
	}
	traces := append([]EvalTrace(nil), payload.Traces...)
	capabilities := make([]string, 0, len(payload.Capabilities))
	caps := make(map[string]struct{}, len(payload.Capabilities))
	for _, raw := range payload.Capabilities {
		name, valid := canonicalCapabilityName(raw)
		if !valid {
			return sandboxFail(ErrBadSnapshot, "snapshot contains invalid capability %q", raw)
		}
		if _, exists := caps[name]; exists {
			continue
		}
		caps[name] = struct{}{}
		capabilities = append(capabilities, name)
	}
	sequence := payload.Sequence
	for _, trace := range traces {
		if trace.Seq > sequence {
			sequence = trace.Seq
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.stats = payload.Stats
	s.traces = traces
	s.capOrder = capabilities
	s.caps = caps
	s.traceSeq = sequence
	s.state = StateIdle
	return nil
}

func (s *TemplateInjectionSandbox) capabilitySnapshot() map[string]struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	caps := make(map[string]struct{}, len(s.caps))
	for name := range s.caps {
		caps[name] = struct{}{}
	}
	return caps
}

func (s *TemplateInjectionSandbox) accountCompile(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		s.stats.Compiled++
		return
	}
	s.stats.Rejected++
	countRejectionLocked(&s.stats, err)
	if errors.Is(err, ErrBadTemplate) || errors.Is(err, ErrBadExpression) || errors.Is(err, ErrInputTooLarge) || errors.Is(err, ErrBadContext) {
		s.stats.ParseErrors++
	}
}

func (s *TemplateInjectionSandbox) commitEvaluation(started time.Time, counters evaluationCounters, err error) EvalTrace {
	elapsed := time.Since(started)
	state := StateSucceeded
	reason := ""
	if err != nil {
		reason = err.Error()
		switch {
		case errors.Is(err, ErrCanceled):
			state = StateCanceled
		case errors.Is(err, ErrTimeout):
			state = StateTimedOut
		default:
			state = StateRejected
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.traceSeq++
	trace := EvalTrace{
		Seq:             s.traceSeq,
		State:           state,
		Nodes:           counters.Nodes,
		Depth:           counters.Depth,
		CapabilityCalls: counters.CapabilityCalls,
		OutputBytes:     counters.OutputBytes,
		Elapsed:         elapsed,
		Reason:          reason,
	}
	s.traces = append(s.traces, trace)
	if len(s.traces) > maxRetainedTraces {
		s.traces = s.traces[len(s.traces)-maxRetainedTraces:]
	}
	s.stats.Evaluations++
	if err == nil {
		s.stats.Succeeded++
		s.stats.NodesVisited += counters.Nodes
		if counters.Depth > s.stats.MaxDepthSeen {
			s.stats.MaxDepthSeen = counters.Depth
		}
		s.stats.OutputBytes += counters.OutputBytes
	} else if state == StateCanceled {
		s.stats.Canceled++
	} else if state == StateTimedOut {
		s.stats.Timeouts++
	} else {
		s.stats.Rejected++
		countRejectionLocked(&s.stats, err)
		if errors.Is(err, ErrBadTemplate) || errors.Is(err, ErrBadExpression) || errors.Is(err, ErrInputTooLarge) || errors.Is(err, ErrBadContext) {
			s.stats.ParseErrors++
		}
	}
	s.state = state
	return trace
}

func countRejectionLocked(stats *SandboxStats, err error) {
	switch {
	case errors.Is(err, ErrEscapeAttempt):
		stats.EscapeBlocked++
	case errors.Is(err, ErrCapabilityDenied):
		stats.CapabilityDenied++
	case errors.Is(err, ErrDepthBudget), errors.Is(err, ErrNodeBudget), errors.Is(err, ErrOutputBudget):
		stats.BudgetExhausted++
	}
}

func normalizeSandboxConfig(cfg SandboxConfig) (SandboxConfig, error) {
	if cfg.MaxTemplateBytes == 0 {
		cfg.MaxTemplateBytes = DefaultMaxTemplateBytes
	}
	if cfg.MaxDepth == 0 {
		cfg.MaxDepth = DefaultMaxDepth
	}
	if cfg.MaxNodes == 0 {
		cfg.MaxNodes = DefaultMaxNodes
	}
	if cfg.MaxOutputBytes == 0 {
		cfg.MaxOutputBytes = DefaultMaxOutputBytes
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.MaxTemplateBytes < 0 || cfg.MaxDepth < 0 || cfg.MaxNodes < 0 || cfg.MaxOutputBytes < 0 || cfg.Timeout < 0 {
		return cfg, sandboxFail(ErrInvalidConfig, "sandbox bounds and timeout must be non-negative")
	}
	if cfg.MaxDepth > DefaultMaxDepth {
		cfg.MaxDepth = DefaultMaxDepth
	}
	if cfg.MaxNodes > DefaultMaxNodes {
		cfg.MaxNodes = DefaultMaxNodes
	}
	if cfg.MaxOutputBytes > DefaultMaxOutputBytes {
		cfg.MaxOutputBytes = DefaultMaxOutputBytes
	}
	if cfg.Timeout > DefaultTimeout {
		cfg.Timeout = DefaultTimeout
	}
	if cfg.Capabilities == nil {
		cfg.Capabilities = append([]string(nil), DefaultCapabilities...)
	}
	normalized := make([]string, 0, len(cfg.Capabilities))
	seen := make(map[string]struct{}, len(cfg.Capabilities))
	var configErr error
	for _, raw := range cfg.Capabilities {
		name, valid := canonicalCapabilityName(raw)
		if !valid {
			if configErr == nil {
				configErr = sandboxFail(ErrInvalidConfig, "capability name %q is not a safe normalized identifier", raw)
			}
			continue
		}
		if _, duplicate := seen[name]; duplicate {
			continue
		}
		seen[name] = struct{}{}
		normalized = append(normalized, name)
	}
	cfg.Capabilities = normalized
	return cfg, configErr
}

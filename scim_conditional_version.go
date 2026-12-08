package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while comparing strong versions and applying conditional
// patches to a resource.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrResourceExists       = errors.New("resource already exists")
	ErrUnknownResource      = errors.New("resource unknown")
	ErrPreconditionRequired = errors.New("precondition required")
	ErrPreconditionFailed   = errors.New("precondition failed")
	ErrWeakVersion          = errors.New("weak version tag rejected")
	ErrPatchPath            = errors.New("unsupported patch path")
	ErrOpBudget             = errors.New("patch operation budget exhausted")
	ErrBodyTooLarge         = errors.New("request body exceeds the byte budget")
	ErrDigestBudget         = errors.New("version digest budget exhausted")
	ErrBatchBudget          = errors.New("batch entry budget exhausted")
	ErrBadSnapshot          = errors.New("malformed snapshot")
)

// VersionConfig carries the hard limits of every conditional request.
type VersionConfig struct {
	MaxPatchOperations int
	MaxBodyBytes       int
	MaxDigestBytes     int
	MaxBatchEntries    int
	RequireIfMatch     bool
}

// ResourceRecord is one versioned resource. Version is the strong tag derived
// from the variable attributes only; Generation counts writes.
type ResourceRecord struct {
	ResourceID string
	Version    string
	Generation uint64
	LastWriter string
	Attributes map[string]string
}

// PatchOperation is one add, replace or remove step of a patch.
type PatchOperation struct {
	Op    string
	Path  string
	Value string
}

// ConditionRequest is one conditional write. IfMatch carries the expected
// strong tags, HeaderType is "strong" or "weak" and Body is the raw payload.
type ConditionRequest struct {
	ResourceID string
	Writer     string
	IfMatch    []string
	HeaderType string
	Operations []PatchOperation
	Body       []byte
}

// ConditionalResult reports the outcome of one conditional write.
type ConditionalResult struct {
	ResourceID string
	Version    string
	Generation uint64
	Applied    int
	NoOp       bool
}

// BatchOutcome collects the per entry results of a batch.
type BatchOutcome struct {
	Results []ConditionalResult
	Failed  int
}

// VersionStats reports resource and request counters.
type VersionStats struct {
	Created   int
	Updated   int
	NoOp      int
	Conflicts int
	Rejected  int
	Restored  int
}

// ScimConditionalVersion owns the resource records, their strong versions and
// the generation history used by rollback.
type ScimConditionalVersion struct {
	cfg VersionConfig
	mu  sync.Mutex
}

// NewScimConditionalVersion builds an empty resource store.
func NewScimConditionalVersion(cfg VersionConfig) *ScimConditionalVersion {
	return &ScimConditionalVersion{cfg: cfg}
}

// Config returns the limits the store was built with.
func (s *ScimConditionalVersion) Config() VersionConfig {
	return s.cfg
}

// ComputeVersion returns the strong version tag of a canonicalised attribute
// set. Attribute order must not influence the result.
func (s *ScimConditionalVersion) ComputeVersion(attrs map[string]string) (string, error) {
	return "", errNotImplemented
}

// IsStrongTag reports whether the tag is a quoted strong version without the
// weak prefix.
func (s *ScimConditionalVersion) IsStrongTag(tag string) bool {
	return false
}

// CreateResource registers a new resource at generation one.
func (s *ScimConditionalVersion) CreateResource(resourceID string, writer string, attrs map[string]string) (ResourceRecord, error) {
	return ResourceRecord{}, errNotImplemented
}

// Resource returns a copy of one resource record.
func (s *ScimConditionalVersion) Resource(resourceID string) (ResourceRecord, bool) {
	return ResourceRecord{}, false
}

// ConditionalUpdate compares the expected version with the current one and
// applies the whole patch atomically only when they are equal.
func (s *ScimConditionalVersion) ConditionalUpdate(req ConditionRequest) (ConditionalResult, error) {
	return ConditionalResult{}, errNotImplemented
}

// BatchUpdate runs one version comparison per entry, each against its own
// snapshot of the resource version.
func (s *ScimConditionalVersion) BatchUpdate(reqs []ConditionRequest) (BatchOutcome, error) {
	return BatchOutcome{}, errNotImplemented
}

// Rollback restores the attributes of a previous version into a new
// generation.
func (s *ScimConditionalVersion) Rollback(resourceID string, targetVersion string, writer string) (ResourceRecord, error) {
	return ResourceRecord{}, errNotImplemented
}

// DeleteResource removes one resource.
func (s *ScimConditionalVersion) DeleteResource(resourceID string) error {
	return errNotImplemented
}

// Stats reports resource and request counters.
func (s *ScimConditionalVersion) Stats() VersionStats {
	return VersionStats{}
}

// Snapshot exports resources, their versions, generations and attribute sets.
func (s *ScimConditionalVersion) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole store from a snapshot.
func (s *ScimConditionalVersion) Restore(data []byte) error {
	return errNotImplemented
}

package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while validating service binding records, following alias
// chains and replacing cached record generations.
var (
	ErrInvalidTarget   = errors.New("target name invalid")
	ErrDuplicateParam  = errors.New("duplicate service parameter")
	ErrBadParam        = errors.New("service parameter value invalid")
	ErrUnknownMandate  = errors.New("mandatory key not understood")
	ErrStaleGeneration = errors.New("record generation not newer")
	ErrUnavailable     = errors.New("no usable record set")
	ErrExpired         = errors.New("record set expired")
	ErrDepth           = errors.New("alias chain too deep")
	ErrAliasLoop       = errors.New("alias chain loops")
	ErrBadSnapshot     = errors.New("snapshot rejected")
	ErrInvalidLimits   = errors.New("limits invalid")
)

// Service parameter keys understood by this resolver.
const (
	ParamMandatory = 0
	ParamALPN      = 1
	ParamPort      = 3
	ParamIPv4Hint  = 4
	ParamECH       = 5
	ParamIPv6Hint  = 6
)

// SvcParam is one service parameter entry.
type SvcParam struct {
	Key   int
	Value []byte
}

// BindingRecord is one service binding record of a record set.
type BindingRecord struct {
	Priority     uint16
	Target       string
	Params       []SvcParam
	TTL          uint32
	DNSSECStatus string
}

// RecordSet is the cached record set of one owner name.
type RecordSet struct {
	Owner      string
	Generation uint64
	Records    []BindingRecord
	StoredAt   int64
}

// ResolveResult is the usable outcome of a service binding resolution.
type ResolveResult struct {
	AliasChain []string
	Target     string
	Port       int
	Transports []string
	Encrypted  bool
}

// ResolveOptions carries the logical time of one resolution.
type ResolveOptions struct {
	Now int64
}

// BindingLimits carries the hard bounds applied to a record set.
type BindingLimits struct {
	MaxDepth      int
	MaxParams     int
	MaxParamBytes int
}

// BindingStats counts resolutions and rejections since creation.
type BindingStats struct {
	Queries  int
	Aliases  int
	Rejected int
}

// SvcbServiceBinding validates service binding records, follows alias mode
// chains and replaces cached generations atomically.
type SvcbServiceBinding struct {
	maxDepth int
}

// NewSvcbServiceBinding returns a resolver with the given alias depth limit.
func NewSvcbServiceBinding(maxDepth int) *SvcbServiceBinding {
	return &SvcbServiceBinding{maxDepth: maxDepth}
}

// SetLimits replaces the record set limits.
func (b *SvcbServiceBinding) SetLimits(limits BindingLimits) error {
	return errNotImplemented
}

// SetDNSSECPolicy selects whether only secure records may be used.
func (b *SvcbServiceBinding) SetDNSSECPolicy(requireSecure bool) error {
	return errNotImplemented
}

// PutRecords stores one generation of a record set for an owner.
func (b *SvcbServiceBinding) PutRecords(owner string, generation uint64, records []BindingRecord, now int64) error {
	return errNotImplemented
}

// Records reports the unexpired records of an owner.
func (b *SvcbServiceBinding) Records(owner string, now int64) []BindingRecord {
	return nil
}

// ValidateRecord checks one binding record in isolation.
func (b *SvcbServiceBinding) ValidateRecord(rec BindingRecord) error {
	return errNotImplemented
}

// Resolve follows alias records and returns the final service parameters.
func (b *SvcbServiceBinding) Resolve(owner string, opts ResolveOptions) (ResolveResult, error) {
	return ResolveResult{}, errNotImplemented
}

// Generation reports the stored generation of an owner.
func (b *SvcbServiceBinding) Generation(owner string) uint64 {
	return 0
}

// Evict removes the cached record set of an owner.
func (b *SvcbServiceBinding) Evict(owner string) bool {
	return false
}

// Snapshot freezes every cached record set.
func (b *SvcbServiceBinding) Snapshot() map[string]RecordSet {
	return nil
}

// Restore replaces the cache with a frozen snapshot.
func (b *SvcbServiceBinding) Restore(snap map[string]RecordSet) error {
	return errNotImplemented
}

// Stats reports accumulated resolution counters.
func (b *SvcbServiceBinding) Stats() BindingStats {
	return BindingStats{}
}

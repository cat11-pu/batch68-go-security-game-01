package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented is returned by every operation whose behaviour is described
// by its comment but is not supplied yet. Pure getters return the current
// recorded value instead.
var errNotImplemented = errors.New("not implemented")

// Errors reported while registering policies, issuing attestations, admitting,
// revoking and expiring them, honouring the attestation budgets, sweeping
// retained shells and restoring a snapshot.
var (
	ErrInvalidImageDigest   = errors.New("attestation ledger: invalid image digest")
	ErrInvalidAttestationID = errors.New("attestation ledger: invalid attestation identifier")
	ErrInvalidPolicyID      = errors.New("attestation ledger: invalid policy identifier")
	ErrInvalidPredicate     = errors.New("attestation ledger: invalid predicate type")
	ErrBadConfig            = errors.New("attestation ledger: invalid configuration")
	ErrBudgetBelowUsage     = errors.New("attestation ledger: ceiling below current usage")
	ErrPolicyExists         = errors.New("attestation ledger: policy already registered")
	ErrPolicyUnknown        = errors.New("attestation ledger: policy unknown")
	ErrPolicyRetired        = errors.New("attestation ledger: policy is retired")
	ErrPolicyLive           = errors.New("attestation ledger: policy still holds attestations")
	ErrPolicyLimit          = errors.New("attestation ledger: policy limit reached")
	ErrAttestationExists    = errors.New("attestation ledger: attestation already issued")
	ErrAttestationUnknown   = errors.New("attestation ledger: attestation unknown")
	ErrAttestationAdmitted  = errors.New("attestation ledger: attestation already admitted")
	ErrAttestationRevoked   = errors.New("attestation ledger: attestation is revoked")
	ErrAttestationExpired   = errors.New("attestation ledger: attestation is expired")
	ErrImageUnknown         = errors.New("attestation ledger: image unknown")
	ErrImageLimit           = errors.New("attestation ledger: image limit reached")
	ErrImageMismatch        = errors.New("attestation ledger: attestation belongs to another image")
	ErrPolicyMismatch       = errors.New("attestation ledger: attestation belongs to another policy")
	ErrPredicateMismatch    = errors.New("attestation ledger: predicate does not match the policy")
	ErrBudget               = errors.New("attestation ledger: attestation budget exhausted")
	ErrStaleVersion         = errors.New("attestation ledger: stale attestation version")
	ErrBadSnapshot          = errors.New("attestation ledger: malformed snapshot")
)

// Policy states kept by the ledger.
const (
	PolicyActive  = "active"
	PolicyRetired = "retired"
)

// Attestation states kept by the ledger.
const (
	AttestationValid    = "valid"
	AttestationAdmitted = "admitted"
	AttestationRevoked  = "revoked"
	AttestationExpired  = "expired"
)

// Reasons recorded on admission verdicts.
const (
	ReasonAdmitted = "admitted"
)

// Identifier and configuration bounds of one ledger.
const (
	// MaxImageDigestBytes bounds an image digest. A digest is non-empty, at
	// most this many bytes and contains no whitespace or control bytes.
	MaxImageDigestBytes = 256

	// MaxAttestationIDBytes bounds an attestation identifier the same way.
	MaxAttestationIDBytes = 160

	// MaxPolicyIDBytes bounds a policy identifier the same way.
	MaxPolicyIDBytes = 128

	// MaxPredicateTypeBytes bounds a predicate type the same way.
	MaxPredicateTypeBytes = 256

	DefaultMaxPolicies          = 4096
	MaxPoliciesLimit            = 65536
	DefaultMaxAttestations      = 50000
	MaxAttestationsLimit        = 500000
	DefaultMaxImages            = 10000
	MaxImagesLimit              = 100000
	DefaultMaxPerImage          = 8
	MaxPerImageLimit            = 256
	DefaultMaxPerPolicy         = 50000
	MaxPerPolicyLimit           = 500000
	DefaultValidityGenerations  = 4
	MaxValidityGenerations      = 256
	DefaultRetentionGenerations = 2
	MaxRetentionGenerations     = 64
	DefaultSweepBudget          = 256
	MaxSweepBudget              = 4096
)

// Config bounds one attestation ledger. MaxPolicies is the ceiling on
// registered policies, MaxAttestations the ceiling on live attestations
// (valid plus admitted) across the ledger, MaxImages the ceiling on images with
// live attestations, MaxPerImage the ceiling on live attestations of one image
// and MaxPerPolicy the ceiling on live attestations of one policy.
// ValidityGenerations is how many generations an issued attestation stays
// valid. RetentionGenerations is how many generations a terminal attestation
// shell is kept before a sweep may reclaim it. SweepBudget bounds how many
// attestation records one sweep pass inspects.
//
// A zero or negative value is replaced by the documented default by the
// constructor; the constructor clips a value above its hard bound, while
// Configure rejects such a value.
type Config struct {
	MaxPolicies          int
	MaxAttestations      int
	MaxImages            int
	MaxPerImage          int
	MaxPerPolicy         int
	ValidityGenerations  uint64
	RetentionGenerations uint64
	SweepBudget          int
}

// PolicyRecord is the visible view of one registered policy. Attestations is
// the number of live attestations bound to it and Admitted the number already
// admitted. Sequence is the position of the registration in the ledger-wide
// order.
type PolicyRecord struct {
	PolicyID      string
	PredicateType string
	State         string
	Sequence      uint64
	CreatedAt     int64
	Attestations  int
	Admitted      int
}

// AttestationSpec asks to issue one attestation.
type AttestationSpec struct {
	AttestationID string
	ImageDigest   string
	PolicyID      string
	PredicateType string
}

// AttestationRecord is the visible view of one issued attestation. Version
// starts at one and grows by one on every admission, revocation or expiry.
// Sequence is the position of the issue in the ledger-wide order. ExpiresAt is
// the last generation at which the attestation may still be admitted.
// AdmittedAt, RevokedAt and ExpiredAt are zero until the matching transition
// happens.
type AttestationRecord struct {
	AttestationID string
	ImageDigest   string
	PolicyID      string
	PredicateType string
	State         string
	Version       uint32
	Sequence      uint64
	IssuedAt      int64
	ExpiresAt     uint64
	AdmittedAt    int64
	RevokedAt     int64
	ExpiredAt     int64
}

// VerifyResult reports one accepted admission.
type VerifyResult struct {
	AttestationID string
	ImageDigest   string
	PolicyID      string
	Admitted      bool
	Reason        string
	Version       uint32
	Generation    uint64
}

// ImageSummary aggregates the retained attestations of one image. Sequence is
// the issue sequence of the first attestation recorded for the image.
type ImageSummary struct {
	ImageDigest  string
	Attestations int
	Valid        int
	Admitted     int
	Revoked      int
	Expired      int
	Sequence     uint64
}

// PolicySummary aggregates one policy and the attestations bound to it.
type PolicySummary struct {
	PolicyID      string
	PredicateType string
	State         string
	Attestations  int
	Valid         int
	Admitted      int
	Revoked       int
	Expired       int
	Total         int
}

// SweepReport is the outcome of one bounded retention pass. Reclaimed counts
// terminal attestation shells released by this pass and Retained the
// attestation count afterwards.
type SweepReport struct {
	Examined   int
	Reclaimed  int
	Retained   int
	BudgetLeft int
	Generation uint64
}

// Stats counts the activity of one ledger. Rejected counts every mutating call
// that was refused, including validation, conflict, budget, binding and
// stale-version refusals.
type Stats struct {
	Policies     int
	Attestations int
	Images       int
	Issued       uint64
	Verified     uint64
	Revoked      uint64
	Expirations  uint64
	Registered   uint64
	Dropped      uint64
	Rejected     uint64
	Swept        uint64
	Reclaimed    int64
	Generation   uint64
	Sequence     uint64
}

// policyEntry is one policy plus the attestations bound to it.
type policyEntry struct {
	record      PolicyRecord
	attestation []string
}

// imageEntry groups the retained attestation identifiers of one image and
// caches the image-wide counters.
type imageEntry struct {
	summary ImageSummary
	records []string
}

// attestationEntry is one attestation plus its private retention marker.
type attestationEntry struct {
	record      AttestationRecord
	retireAt    uint64
	policySlot  int
	imageSlot   int
	policyID    string
	imageDigest string
}

// AttestationLedger couples an attestation store with a policy index over one
// shared sequence, one shared set of attestation budgets and one shared
// retention generation. Every issue is bound to one policy and one image;
// every admission, revocation and expiry updates the record, the policy
// counters and the image counters in the same step.
type AttestationLedger struct {
	mu           sync.Mutex
	cfg          Config
	generation   uint64
	sequence     uint64
	policies     map[string]*policyEntry
	policyOrder  []string
	attestations map[string]*attestationEntry
	attestOrder  []string
	images       map[string]*imageEntry
	imageOrder   []string
	cursor       int
	stats        Stats
}

// NewAttestationLedger returns a ready ledger. A zero or out-of-range
// configuration is clipped to the documented defaults and hard bounds; the
// returned object is never nil. The ledger starts at generation one.
func NewAttestationLedger(cfg Config) *AttestationLedger {
	cfg = normalizeAttestationConfig(cfg)
	return &AttestationLedger{
		cfg:          cfg,
		generation:   1,
		policies:     make(map[string]*policyEntry),
		attestations: make(map[string]*attestationEntry),
		images:       make(map[string]*imageEntry),
		stats:        Stats{Generation: 1},
	}
}

// Config returns the effective configuration of the ledger.
func (c *AttestationLedger) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard
// bounds with ErrBadConfig. A policy, live-attestation, image, per-image or
// per-policy ceiling below the current usage is rejected with
// ErrBudgetBelowUsage. Existing policies, attestations, the sequence, the
// generation and the counters are kept on success.
func (c *AttestationLedger) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current validity and retention generation.
func (c *AttestationLedger) Generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generation
}

// RotateGeneration advances the generation and returns the new value.
func (c *AttestationLedger) RotateGeneration() uint64 {
	return 0
}

// RegisterPolicy records one active policy at the next ledger-wide sequence.
// An empty, over-long or whitespace-bearing identifier or predicate type is
// rejected with ErrInvalidPolicyID or ErrInvalidPredicate; an already
// registered policy with ErrPolicyExists; a full catalogue with ErrPolicyLimit.
func (c *AttestationLedger) RegisterPolicy(policyID, predicateType string, at int64) (PolicyRecord, error) {
	return PolicyRecord{}, errNotImplemented
}

// DropPolicy removes one policy that holds no retained attestation. A policy
// that still holds attestations is rejected with ErrPolicyLive; an unknown
// policy with ErrPolicyUnknown.
func (c *AttestationLedger) DropPolicy(policyID string) error {
	return errNotImplemented
}

// Attest issues one valid attestation bound to one active policy and one image.
// The identifiers and the predicate type are validated first; an empty,
// over-long or whitespace-bearing value is rejected with
// ErrInvalidAttestationID, ErrInvalidImageDigest, ErrInvalidPolicyID or
// ErrInvalidPredicate before any policy lookup. The predicate type must then
// equal the policy predicate, otherwise the call is rejected with
// ErrPredicateMismatch. An unknown policy is rejected with ErrPolicyUnknown, a
// retired policy with ErrPolicyRetired and a duplicate identifier with
// ErrAttestationExists. A full live-attestation, image, per-image or per-policy
// budget is rejected with ErrBudget and a new image beyond MaxImages with
// ErrImageLimit.
func (c *AttestationLedger) Attest(spec AttestationSpec, at int64) (AttestationRecord, error) {
	return AttestationRecord{}, errNotImplemented
}

// Verify admits one valid attestation for one image and one policy exactly
// once. The identifiers are validated first; an unknown policy is rejected
// with ErrPolicyUnknown and an unknown attestation with ErrAttestationUnknown
// before the binding checks. The image, policy and predicate bindings must then
// match the record, otherwise the call is rejected with ErrImageMismatch or
// ErrPolicyMismatch. expectVersion must equal the current version, otherwise
// the call is rejected with ErrStaleVersion. The version check, the binding
// check, the state transition, the policy counters and the image counters must
// be one atomic step: when several callers race on the same attestation with
// the same expected version exactly one may succeed. Already admitted, revoked
// and expired attestations are rejected with the error that matches their
// state.
func (c *AttestationLedger) Verify(imageDigest, attestationID, policyID string, expectVersion uint32, at int64) (VerifyResult, error) {
	return VerifyResult{}, errNotImplemented
}

// RevokeAttestation revokes one valid attestation. expectVersion must equal the
// current version, otherwise the call is rejected with ErrStaleVersion. An
// admitted attestation is rejected with ErrAttestationAdmitted, an already
// revoked one with ErrAttestationRevoked and an expired one with
// ErrAttestationExpired.
func (c *AttestationLedger) RevokeAttestation(attestationID string, expectVersion uint32, at int64) (AttestationRecord, error) {
	return AttestationRecord{}, errNotImplemented
}

// ExpireAttestation expires one valid attestation. expectVersion must equal the
// current version, otherwise the call is rejected with ErrStaleVersion. An
// admitted attestation is rejected with ErrAttestationAdmitted, a revoked one
// with ErrAttestationRevoked and an already expired one with
// ErrAttestationExpired.
func (c *AttestationLedger) ExpireAttestation(attestationID string, expectVersion uint32, at int64) (AttestationRecord, error) {
	return AttestationRecord{}, errNotImplemented
}

// PeekAttestation reports one retained attestation after exactly one
// attestation-store lookup and never changes its state. An invalid identifier
// is rejected with ErrInvalidAttestationID; an unknown one with
// ErrAttestationUnknown.
func (c *AttestationLedger) PeekAttestation(attestationID string) (AttestationRecord, error) {
	return AttestationRecord{}, errNotImplemented
}

// ImageAttestations lists the retained attestations of one image newest issue
// first. A limit below one or an unknown image returns an empty list.
func (c *AttestationLedger) ImageAttestations(imageDigest string, limit int) []AttestationRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.images[imageDigest]
	if !ok || limit < 1 {
		return nil
	}
	if limit > len(entry.records) {
		limit = len(entry.records)
	}
	out := make([]AttestationRecord, 0, limit)
	for i := len(entry.records) - 1; i >= 0 && len(out) < limit; i-- {
		if record, ok := c.attestations[entry.records[i]]; ok {
			out = append(out, record.record)
		}
	}
	sortAttestationRecords(out)
	return out
}

// ImageSummary reports the retained-attestation counters of one image. An
// unknown image is rejected with ErrImageUnknown.
func (c *AttestationLedger) ImageSummary(imageDigest string) (ImageSummary, error) {
	return ImageSummary{}, errNotImplemented
}

// PolicySummary reports the retained-attestation counters of one policy. An
// unknown policy is rejected with ErrPolicyUnknown.
func (c *AttestationLedger) PolicySummary(policyID string) (PolicySummary, error) {
	return PolicySummary{}, errNotImplemented
}

// RecentImages lists image summaries newest first. A limit below one returns an
// empty list.
func (c *AttestationLedger) RecentImages(limit int) []ImageSummary {
	c.mu.Lock()
	defer c.mu.Unlock()
	if limit < 1 {
		return nil
	}
	if limit > len(c.imageOrder) {
		limit = len(c.imageOrder)
	}
	out := make([]ImageSummary, 0, limit)
	for i := len(c.imageOrder) - 1; i >= 0 && len(out) < limit; i-- {
		if entry, ok := c.images[c.imageOrder[i]]; ok {
			out = append(out, entry.summary)
		}
	}
	return out
}

// PolicyCount reports how many policies the ledger retains.
func (c *AttestationLedger) PolicyCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.policies)
}

// AttestationCount reports how many attestations the ledger retains, including
// terminal shells that have not been swept.
func (c *AttestationLedger) AttestationCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.attestations)
}

// ImageCount reports how many images with retained attestations the ledger
// holds.
func (c *AttestationLedger) ImageCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.images)
}

// Sequence reports the ledger-wide sequence of the most recent accepted issue
// or registration, zero when nothing was recorded yet.
func (c *AttestationLedger) Sequence() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sequence
}

// Sweep reclaims revoked and expired attestation shells whose retention window
// has run out, releases their policy and image slots and drops images that no
// longer hold any attestation. One pass inspects at most SweepBudget records
// and resumes from the previous position; valid and admitted records are
// untouched.
func (c *AttestationLedger) Sweep() (SweepReport, error) {
	return SweepReport{}, errNotImplemented
}

// LastSweep reports the outcome of the latest retention pass.
func (c *AttestationLedger) LastSweep() SweepReport {
	return SweepReport{}
}

// Stats returns the counters and current gauges of the ledger.
func (c *AttestationLedger) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := c.stats
	stats.Policies = len(c.policies)
	stats.Attestations = len(c.attestations)
	stats.Images = len(c.images)
	stats.Generation = c.generation
	stats.Sequence = c.sequence
	return stats
}

// Validate checks that the policy index, the image index, the attestation store
// and the counters agree with each other. Any disagreement is reported as an
// ordinary error.
func (c *AttestationLedger) Validate() error {
	return errNotImplemented
}

// Snapshot returns one opaque, self-contained image of the ledger: the
// effective configuration, the generation, the ledger-wide sequence, every
// retained policy, every retained attestation, every image summary and the
// counters of the ledger. A ledger restored from the image answers every check
// and continues every issue, admission, revocation, expiry and sweep exactly
// like the source.
func (c *AttestationLedger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore validates a snapshot in full and only then replaces the ledger state.
// A nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the ledger unchanged.
func (c *AttestationLedger) Restore(data []byte) error {
	return errNotImplemented
}

// normalizeAttestationConfig clips a configuration into the documented bounds.
func normalizeAttestationConfig(cfg Config) Config {
	if cfg.MaxPolicies <= 0 {
		cfg.MaxPolicies = DefaultMaxPolicies
	}
	if cfg.MaxPolicies > MaxPoliciesLimit {
		cfg.MaxPolicies = MaxPoliciesLimit
	}
	if cfg.MaxAttestations <= 0 {
		cfg.MaxAttestations = DefaultMaxAttestations
	}
	if cfg.MaxAttestations > MaxAttestationsLimit {
		cfg.MaxAttestations = MaxAttestationsLimit
	}
	if cfg.MaxImages <= 0 {
		cfg.MaxImages = DefaultMaxImages
	}
	if cfg.MaxImages > MaxImagesLimit {
		cfg.MaxImages = MaxImagesLimit
	}
	if cfg.MaxPerImage <= 0 {
		cfg.MaxPerImage = DefaultMaxPerImage
	}
	if cfg.MaxPerImage > MaxPerImageLimit {
		cfg.MaxPerImage = MaxPerImageLimit
	}
	if cfg.MaxPerImage > cfg.MaxAttestations {
		cfg.MaxPerImage = cfg.MaxAttestations
	}
	if cfg.MaxPerPolicy <= 0 {
		cfg.MaxPerPolicy = DefaultMaxPerPolicy
	}
	if cfg.MaxPerPolicy > MaxPerPolicyLimit {
		cfg.MaxPerPolicy = MaxPerPolicyLimit
	}
	if cfg.MaxPerPolicy > cfg.MaxAttestations {
		cfg.MaxPerPolicy = cfg.MaxAttestations
	}
	if cfg.ValidityGenerations == 0 {
		cfg.ValidityGenerations = DefaultValidityGenerations
	}
	if cfg.ValidityGenerations > MaxValidityGenerations {
		cfg.ValidityGenerations = MaxValidityGenerations
	}
	if cfg.RetentionGenerations == 0 {
		cfg.RetentionGenerations = DefaultRetentionGenerations
	}
	if cfg.RetentionGenerations > MaxRetentionGenerations {
		cfg.RetentionGenerations = MaxRetentionGenerations
	}
	if cfg.SweepBudget <= 0 {
		cfg.SweepBudget = DefaultSweepBudget
	}
	if cfg.SweepBudget > MaxSweepBudget {
		cfg.SweepBudget = MaxSweepBudget
	}
	return cfg
}

// validateAttestationConfig reports whether a configuration is inside the hard
// bounds.
func validateAttestationConfig(cfg Config) error {
	if cfg.MaxPolicies < 1 || cfg.MaxPolicies > MaxPoliciesLimit {
		return ErrBadConfig
	}
	if cfg.MaxAttestations < 1 || cfg.MaxAttestations > MaxAttestationsLimit {
		return ErrBadConfig
	}
	if cfg.MaxImages < 1 || cfg.MaxImages > MaxImagesLimit {
		return ErrBadConfig
	}
	if cfg.MaxPerImage < 1 || cfg.MaxPerImage > MaxPerImageLimit || cfg.MaxPerImage > cfg.MaxAttestations {
		return ErrBadConfig
	}
	if cfg.MaxPerPolicy < 1 || cfg.MaxPerPolicy > MaxPerPolicyLimit || cfg.MaxPerPolicy > cfg.MaxAttestations {
		return ErrBadConfig
	}
	if cfg.ValidityGenerations < 1 || cfg.ValidityGenerations > MaxValidityGenerations {
		return ErrBadConfig
	}
	if cfg.RetentionGenerations < 1 || cfg.RetentionGenerations > MaxRetentionGenerations {
		return ErrBadConfig
	}
	if cfg.SweepBudget < 1 || cfg.SweepBudget > MaxSweepBudget {
		return ErrBadConfig
	}
	return nil
}

// validAttestationLabel reports whether an identifier, digest or predicate
// type is usable.
func validAttestationLabel(value string, maxBytes int) bool {
	if value == "" || len(value) > maxBytes {
		return false
	}
	for _, r := range value {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// sortAttestationRecords orders records by issue sequence.
func sortAttestationRecords(records []AttestationRecord) {
	sort.Slice(records, func(i, j int) bool { return records[i].Sequence < records[j].Sequence })
}

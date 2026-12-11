package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the mail authentication arbiter.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrDomainUnknown   = errors.New("domain not registered")
	ErrDomainExists    = errors.New("domain already registered")
	ErrDomainPaused    = errors.New("domain paused")
	ErrDomainStatus    = errors.New("invalid domain status")
	ErrEvidenceExists  = errors.New("message evidence already submitted")
	ErrEvidenceUnknown = errors.New("message evidence not found")
	ErrEvidenceUsed    = errors.New("message already evaluated")
	ErrUnaligned       = errors.New("authentication results are not aligned")
	ErrMultipleFrom    = errors.New("message has multiple from domains")
	ErrLookupBudget    = errors.New("dns lookup budget exceeded")
	ErrDomainCap       = errors.New("domain capacity exhausted")
	ErrMessageCap      = errors.New("message capacity exhausted")
	ErrBadSnapshot     = errors.New("malformed snapshot")
)

// Sender dispositions and alignment modes kept by the arbiter.
const (
	DispositionNone       = "none"
	DispositionQuarantine = "quarantine"
	DispositionReject     = "reject"
	AlignmentRelaxed      = "relaxed"
	AlignmentStrict       = "strict"
	DomainActive          = "active"
	DomainPaused          = "paused"
	ActionDeliver         = "deliver"
	ActionQuarantine      = "quarantine"
	ActionReject          = "reject"
)

// MailAuthConfig bounds one mail authentication arbiter.
type MailAuthConfig struct {
	MaxDomains           int
	MaxMessages          int
	MaxLookupsPerMessage int
	MaxDKIMKeysPerDomain int
}

// DomainPolicy is the published sender policy of one domain.
type DomainPolicy struct {
	Disposition string
	Alignment   string
}

// DomainView is the externally visible state of one sender domain.
type DomainView struct {
	Domain      string
	Disposition string
	Alignment   string
	Status      string
	DKIMKeys    int
	Messages    int
}

// MailEvidence is the authentication evidence presented for one message.
type MailEvidence struct {
	MessageID      string
	EnvelopeDomain string
	HeaderDomain   string
	DKIMDomain     string
	FromCount      int
	SPFResult      string
	DKIMResult     string
	Lookups        int
}

// Verdict is the disposition produced for one message.
type Verdict struct {
	MessageID string
	Domain    string
	Action    string
	Aligned   bool
	Applied   bool
}

// MailAuthStats counts the activity of one arbiter.
type MailAuthStats struct {
	Domains         int
	ActiveDomains   int
	Messages        int
	Delivered       int
	Quarantined     int
	Rejected        int
	Unaligned       int
	RejectedBudget  int
	RejectedPaused  int
	Comparisons     int
	TotalLookups    int
	RejectedRepeats int
}

// domainEntry is one sender domain and the state that is not part of its
// public view.
type domainEntry struct {
	view          DomainView
	policy        DomainPolicy
	keyGeneration int
	keyRotations  int
	delivered     int
	quarantined   int
	rejected      int
}

// messageEntry is one submitted piece of evidence and its verdict.
type messageEntry struct {
	evidence  MailEvidence
	verdict   Verdict
	evaluated bool
}

// MailAuthArbiter evaluates SPF and DKIM evidence against the published
// policy of the sender domain.
type MailAuthArbiter struct {
	cfg      MailAuthConfig
	mu       sync.Mutex
	seq      uint64
	domains  map[string]*domainEntry
	messages map[string]*messageEntry
	stats    MailAuthStats
}

// NewMailAuthArbiter builds an empty arbiter with the given bounds.
func NewMailAuthArbiter(cfg MailAuthConfig) *MailAuthArbiter {
	return &MailAuthArbiter{
		cfg:      cfg,
		domains:  make(map[string]*domainEntry),
		messages: make(map[string]*messageEntry),
	}
}

// Configure replaces the bounds of the arbiter.
func (a *MailAuthArbiter) Configure(cfg MailAuthConfig) error {
	return errNotImplemented
}

// Config returns the bounds the arbiter was built with.
func (a *MailAuthArbiter) Config() MailAuthConfig {
	return a.cfg
}

// RegisterDomain publishes the policy of one sender domain.
func (a *MailAuthArbiter) RegisterDomain(domain string, policy DomainPolicy) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// UpdatePolicy replaces the published policy of one sender domain.
func (a *MailAuthArbiter) UpdatePolicy(domain string, policy DomainPolicy) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// Domain returns the public view of one sender domain.
func (a *MailAuthArbiter) Domain(domain string) (DomainView, bool) {
	return DomainView{}, false
}

// Domains lists every registered sender domain in ascending order.
func (a *MailAuthArbiter) Domains() []DomainView {
	return nil
}

// SetDomainStatus activates or pauses one sender domain.
func (a *MailAuthArbiter) SetDomainStatus(domain, status string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// PauseDomain stops one sender domain from accepting new evidence.
func (a *MailAuthArbiter) PauseDomain(domain string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// ResumeDomain reactivates one paused sender domain.
func (a *MailAuthArbiter) ResumeDomain(domain string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// RotateDKIMKey advances the DKIM key generation of one sender domain.
func (a *MailAuthArbiter) RotateDKIMKey(domain string) (DomainView, error) {
	return DomainView{}, errNotImplemented
}

// RemoveDomain deletes one sender domain that has no evidence.
func (a *MailAuthArbiter) RemoveDomain(domain string) error {
	return errNotImplemented
}

// SubmitEvidence records the authentication evidence of one message.
func (a *MailAuthArbiter) SubmitEvidence(evidence MailEvidence) (MailEvidence, error) {
	return MailEvidence{}, errNotImplemented
}

// EvidenceOf returns the evidence stored for one message.
func (a *MailAuthArbiter) EvidenceOf(messageID string) (MailEvidence, bool) {
	return MailEvidence{}, false
}

// Evaluate produces the disposition of one message exactly once.
func (a *MailAuthArbiter) Evaluate(messageID string) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// VerdictOf returns the disposition stored for one message.
func (a *MailAuthArbiter) VerdictOf(messageID string) (Verdict, bool) {
	return Verdict{}, false
}

// MessageCount reports how many messages have evidence.
func (a *MailAuthArbiter) MessageCount() int {
	return 0
}

// DomainCount reports how many sender domains are registered.
func (a *MailAuthArbiter) DomainCount() int {
	return 0
}

// DeliveredCount reports how many messages of one domain were delivered.
func (a *MailAuthArbiter) DeliveredCount(domain string) int {
	return 0
}

// QuarantinedCount reports how many messages of one domain were quarantined.
func (a *MailAuthArbiter) QuarantinedCount(domain string) int {
	return 0
}

// RejectedCount reports how many messages of one domain were rejected.
func (a *MailAuthArbiter) RejectedCount(domain string) int {
	return 0
}

// Sequence reports the next logical sequence number.
func (a *MailAuthArbiter) Sequence() uint64 {
	return 0
}

// Stats reports the counters of the arbiter.
func (a *MailAuthArbiter) Stats() MailAuthStats {
	return MailAuthStats{}
}

// Snapshot exports domains, evidence, verdicts and counters.
func (a *MailAuthArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state with a snapshot.
func (a *MailAuthArbiter) Restore(data []byte) error {
	return errNotImplemented
}

// mailSnapshot is the serialized form written by Snapshot.
type mailSnapshot struct {
	Config   MailAuthConfig
	Seq      uint64
	Domains  []domainSnapshot
	Messages []messageSnapshot
	Stats    MailAuthStats
}

// domainSnapshot is one domain inside a snapshot.
type domainSnapshot struct {
	View          DomainView
	Policy        DomainPolicy
	KeyGeneration int
	KeyRotations  int
	Delivered     int
	Quarantined   int
	Rejected      int
}

// messageSnapshot is one message inside a snapshot.
type messageSnapshot struct {
	Evidence  MailEvidence
	Verdict   Verdict
	Evaluated bool
}

// marshalMailSnapshot encodes a snapshot.
func marshalMailSnapshot(snap mailSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validMailAuthConfig reports whether the bounds are usable.
func validMailAuthConfig(cfg MailAuthConfig) bool {
	return cfg.MaxDomains > 0 && cfg.MaxMessages > 0 && cfg.MaxLookupsPerMessage > 0 && cfg.MaxDKIMKeysPerDomain > 0
}

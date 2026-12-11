package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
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
	keyGeneration int
	keyRotations  int
	delivered     int
	quarantined   int
	rejected      int
}

// messageEntry is one submitted piece of evidence and its verdict.
type messageEntry struct {
	evidence      MailEvidence
	verdict       Verdict
	evaluated     bool
	keyGeneration int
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
		seq:      1,
		domains:  make(map[string]*domainEntry),
		messages: make(map[string]*messageEntry),
	}
}

// Configure replaces the bounds of the arbiter.
func (a *MailAuthArbiter) Configure(cfg MailAuthConfig) error {
	if !validMailAuthConfig(cfg) {
		return ErrInvalidArgument
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = cfg
	return nil
}

// Config returns the bounds the arbiter was built with.
func (a *MailAuthArbiter) Config() MailAuthConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// RegisterDomain publishes the policy of one sender domain.
func (a *MailAuthArbiter) RegisterDomain(domain string, policy DomainPolicy) (DomainView, error) {
	domain = normalizeMailDomain(domain)
	if !validMailDomain(domain) || !validDisposition(policy.Disposition) || !validAlignment(policy.Alignment) {
		return DomainView{}, ErrInvalidArgument
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if !validMailAuthConfig(a.cfg) {
		return DomainView{}, ErrInvalidArgument
	}
	if _, exists := a.domains[domain]; exists {
		return DomainView{}, ErrDomainExists
	}
	if len(a.domains) >= a.cfg.MaxDomains {
		return DomainView{}, ErrDomainCap
	}

	entry := &domainEntry{
		view: DomainView{
			Domain:      domain,
			Disposition: policy.Disposition,
			Alignment:   policy.Alignment,
			Status:      DomainActive,
			DKIMKeys:    1,
			Messages:    0,
		},
		keyGeneration: 1,
	}
	a.domains[domain] = entry
	a.stats.Domains++
	a.stats.ActiveDomains++
	a.seq++
	return entry.view, nil
}

// UpdatePolicy replaces the published policy of one sender domain.
func (a *MailAuthArbiter) UpdatePolicy(domain string, policy DomainPolicy) (DomainView, error) {
	domain = normalizeMailDomain(domain)
	if !validMailDomain(domain) || !validDisposition(policy.Disposition) || !validAlignment(policy.Alignment) {
		return DomainView{}, ErrInvalidArgument
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.domains[domain]
	if !ok {
		return DomainView{}, ErrDomainUnknown
	}
	entry.view.Disposition = policy.Disposition
	entry.view.Alignment = policy.Alignment
	a.seq++
	return entry.view, nil
}

// Domain returns the public view of one sender domain.
func (a *MailAuthArbiter) Domain(domain string) (DomainView, bool) {
	domain = normalizeMailDomain(domain)
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.domains[domain]
	if !ok {
		return DomainView{}, false
	}
	return entry.view, true
}

// Domains lists every registered sender domain in ascending order.
func (a *MailAuthArbiter) Domains() []DomainView {
	a.mu.Lock()
	defer a.mu.Unlock()
	views := make([]DomainView, 0, len(a.domains))
	for _, entry := range a.domains {
		views = append(views, entry.view)
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Domain < views[j].Domain })
	return views
}

// SetDomainStatus activates or pauses one sender domain.
func (a *MailAuthArbiter) SetDomainStatus(domain, status string) (DomainView, error) {
	domain = normalizeMailDomain(domain)
	if !validMailDomain(domain) {
		return DomainView{}, ErrInvalidArgument
	}
	if !validDomainStatus(status) {
		return DomainView{}, ErrDomainStatus
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.domains[domain]
	if !ok {
		return DomainView{}, ErrDomainUnknown
	}
	if entry.view.Status == status {
		return entry.view, nil
	}
	if entry.view.Status == DomainActive && status == DomainPaused {
		if a.stats.ActiveDomains > 0 {
			a.stats.ActiveDomains--
		}
	} else if entry.view.Status == DomainPaused && status == DomainActive {
		a.stats.ActiveDomains++
	}
	entry.view.Status = status
	a.seq++
	return entry.view, nil
}

// PauseDomain stops one sender domain from accepting new evidence.
func (a *MailAuthArbiter) PauseDomain(domain string) (DomainView, error) {
	return a.SetDomainStatus(domain, DomainPaused)
}

// ResumeDomain reactivates one paused sender domain.
func (a *MailAuthArbiter) ResumeDomain(domain string) (DomainView, error) {
	return a.SetDomainStatus(domain, DomainActive)
}

// RotateDKIMKey advances the DKIM key generation of one sender domain.
func (a *MailAuthArbiter) RotateDKIMKey(domain string) (DomainView, error) {
	domain = normalizeMailDomain(domain)
	if !validMailDomain(domain) {
		return DomainView{}, ErrInvalidArgument
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.domains[domain]
	if !ok {
		return DomainView{}, ErrDomainUnknown
	}
	entry.keyGeneration++
	entry.keyRotations++
	if entry.view.DKIMKeys < a.cfg.MaxDKIMKeysPerDomain {
		entry.view.DKIMKeys++
	}
	a.seq++
	return entry.view, nil
}

// RemoveDomain deletes one sender domain that has no evidence.
func (a *MailAuthArbiter) RemoveDomain(domain string) error {
	domain = normalizeMailDomain(domain)
	if !validMailDomain(domain) {
		return ErrInvalidArgument
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.domains[domain]
	if !ok {
		return ErrDomainUnknown
	}
	if entry.view.Messages != 0 {
		return ErrDomainStatus
	}
	delete(a.domains, domain)
	if a.stats.Domains > 0 {
		a.stats.Domains--
	}
	if entry.view.Status == DomainActive && a.stats.ActiveDomains > 0 {
		a.stats.ActiveDomains--
	}
	a.seq++
	return nil
}

// SubmitEvidence records the authentication evidence of one message.
func (a *MailAuthArbiter) SubmitEvidence(evidence MailEvidence) (MailEvidence, error) {
	messageID := strings.TrimSpace(evidence.MessageID)
	if messageID == "" {
		return MailEvidence{}, ErrInvalidArgument
	}
	if evidence.FromCount <= 0 {
		return MailEvidence{}, ErrInvalidArgument
	}
	if evidence.FromCount > 1 {
		return MailEvidence{}, ErrMultipleFrom
	}
	if evidence.Lookups < 0 {
		return MailEvidence{}, ErrInvalidArgument
	}

	headerDomain := normalizeMailDomain(evidence.HeaderDomain)
	if !validMailDomain(headerDomain) {
		return MailEvidence{}, ErrInvalidArgument
	}

	evidence.MessageID = messageID
	evidence.EnvelopeDomain = normalizeMailDomain(evidence.EnvelopeDomain)
	evidence.HeaderDomain = headerDomain
	evidence.DKIMDomain = normalizeMailDomain(evidence.DKIMDomain)
	evidence.SPFResult = strings.TrimSpace(evidence.SPFResult)
	evidence.DKIMResult = strings.TrimSpace(evidence.DKIMResult)

	a.mu.Lock()
	defer a.mu.Unlock()
	if !validMailAuthConfig(a.cfg) {
		return MailEvidence{}, ErrInvalidArgument
	}
	if _, exists := a.messages[messageID]; exists {
		return MailEvidence{}, ErrEvidenceExists
	}
	entry, ok := a.domains[headerDomain]
	if !ok {
		return MailEvidence{}, ErrDomainUnknown
	}
	if entry.view.Status != DomainActive {
		a.stats.RejectedPaused++
		return MailEvidence{}, ErrDomainPaused
	}
	if evidence.Lookups > a.cfg.MaxLookupsPerMessage {
		a.stats.RejectedBudget++
		return MailEvidence{}, ErrLookupBudget
	}
	if len(a.messages) >= a.cfg.MaxMessages {
		return MailEvidence{}, ErrMessageCap
	}

	a.messages[messageID] = &messageEntry{
		evidence:      evidence,
		keyGeneration: entry.keyGeneration,
	}
	entry.view.Messages++
	a.stats.Messages++
	a.stats.TotalLookups += evidence.Lookups
	a.seq++
	return evidence, nil
}

// EvidenceOf returns the evidence stored for one message.
func (a *MailAuthArbiter) EvidenceOf(messageID string) (MailEvidence, bool) {
	messageID = strings.TrimSpace(messageID)
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.messages[messageID]
	if !ok {
		return MailEvidence{}, false
	}
	return entry.evidence, true
}

// Evaluate produces the disposition of one message exactly once.
func (a *MailAuthArbiter) Evaluate(messageID string) (Verdict, error) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return Verdict{}, ErrInvalidArgument
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	message, ok := a.messages[messageID]
	if !ok {
		return Verdict{}, ErrEvidenceUnknown
	}
	if message.evaluated {
		a.stats.RejectedRepeats++
		return message.verdict, ErrEvidenceUsed
	}

	headerDomain := normalizeMailDomain(message.evidence.HeaderDomain)
	entry, ok := a.domains[headerDomain]
	if !ok {
		return Verdict{}, ErrDomainUnknown
	}
	a.stats.Comparisons++

	if entry.view.Status != DomainActive {
		a.stats.RejectedPaused++
		return Verdict{}, ErrDomainPaused
	}
	if message.evidence.Lookups < 0 || message.evidence.Lookups > a.cfg.MaxLookupsPerMessage {
		a.stats.RejectedBudget++
		return Verdict{}, ErrLookupBudget
	}
	if message.evidence.FromCount <= 0 {
		return Verdict{}, ErrInvalidArgument
	}
	if message.evidence.FromCount > 1 {
		return Verdict{}, ErrMultipleFrom
	}

	a.stats.Comparisons++
	if message.keyGeneration != entry.keyGeneration {
		a.stats.Unaligned++
		return Verdict{}, ErrUnaligned
	}

	spfAligned := false
	if isMailPass(message.evidence.SPFResult) {
		a.stats.Comparisons++
		spfAligned = mailDomainsAligned(message.evidence.EnvelopeDomain, headerDomain, entry.view.Alignment)
	}
	dkimAligned := false
	if isMailPass(message.evidence.DKIMResult) {
		a.stats.Comparisons++
		dkimAligned = mailDomainsAligned(message.evidence.DKIMDomain, headerDomain, entry.view.Alignment)
	}
	if !spfAligned && !dkimAligned {
		a.stats.Unaligned++
		return Verdict{}, ErrUnaligned
	}

	action := actionForDisposition(entry.view.Disposition)
	if action == "" {
		return Verdict{}, ErrInvalidArgument
	}
	verdict := Verdict{
		MessageID: messageID,
		Domain:    headerDomain,
		Action:    action,
		Aligned:   true,
		Applied:   true,
	}
	message.verdict = verdict
	message.evaluated = true

	switch action {
	case ActionDeliver:
		entry.delivered++
		a.stats.Delivered++
	case ActionQuarantine:
		entry.quarantined++
		a.stats.Quarantined++
	case ActionReject:
		entry.rejected++
		a.stats.Rejected++
	}
	a.seq++
	return verdict, nil
}

// VerdictOf returns the disposition stored for one message.
func (a *MailAuthArbiter) VerdictOf(messageID string) (Verdict, bool) {
	messageID = strings.TrimSpace(messageID)
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.messages[messageID]
	if !ok || (!entry.evaluated && !entry.verdict.Applied) {
		return Verdict{}, false
	}
	return entry.verdict, true
}

// MessageCount reports how many messages have evidence.
func (a *MailAuthArbiter) MessageCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.messages)
}

// DomainCount reports how many sender domains are registered.
func (a *MailAuthArbiter) DomainCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.domains)
}

// DeliveredCount reports how many messages of one domain were delivered.
func (a *MailAuthArbiter) DeliveredCount(domain string) int {
	domain = normalizeMailDomain(domain)
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.domains[domain]
	if !ok {
		return 0
	}
	return entry.delivered
}

// QuarantinedCount reports how many messages of one domain were quarantined.
func (a *MailAuthArbiter) QuarantinedCount(domain string) int {
	domain = normalizeMailDomain(domain)
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.domains[domain]
	if !ok {
		return 0
	}
	return entry.quarantined
}

// RejectedCount reports how many messages of one domain were rejected.
func (a *MailAuthArbiter) RejectedCount(domain string) int {
	domain = normalizeMailDomain(domain)
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.domains[domain]
	if !ok {
		return 0
	}
	return entry.rejected
}

// Sequence reports the next logical sequence number.
func (a *MailAuthArbiter) Sequence() uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.seq
}

// Stats reports the counters of the arbiter.
func (a *MailAuthArbiter) Stats() MailAuthStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Snapshot exports domains, evidence, verdicts and counters.
func (a *MailAuthArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	snap := mailSnapshot{
		Config: a.cfg,
		Seq:    a.seq,
		Stats:  a.stats,
	}

	domainNames := make([]string, 0, len(a.domains))
	for domain := range a.domains {
		domainNames = append(domainNames, domain)
	}
	sort.Strings(domainNames)
	snap.Domains = make([]domainSnapshot, 0, len(domainNames))
	for _, domain := range domainNames {
		entry := a.domains[domain]
		snap.Domains = append(snap.Domains, domainSnapshot{
			View:          entry.view,
			Policy:        DomainPolicy{Disposition: entry.view.Disposition, Alignment: entry.view.Alignment},
			KeyGeneration: entry.keyGeneration,
			KeyRotations:  entry.keyRotations,
			Delivered:     entry.delivered,
			Quarantined:   entry.quarantined,
			Rejected:      entry.rejected,
		})
	}

	messageIDs := make([]string, 0, len(a.messages))
	for messageID := range a.messages {
		messageIDs = append(messageIDs, messageID)
	}
	sort.Strings(messageIDs)
	snap.Messages = make([]messageSnapshot, 0, len(messageIDs))
	for _, messageID := range messageIDs {
		entry := a.messages[messageID]
		snap.Messages = append(snap.Messages, messageSnapshot{
			Evidence:      entry.evidence,
			Verdict:       entry.verdict,
			Evaluated:     entry.evaluated,
			KeyGeneration: entry.keyGeneration,
		})
	}
	return marshalMailSnapshot(snap)
}

// Restore replaces the whole arbiter state with a snapshot.
func (a *MailAuthArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap mailSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validMailAuthConfig(snap.Config) {
		return ErrBadSnapshot
	}
	if snap.Stats.Domains < 0 || snap.Stats.ActiveDomains < 0 || snap.Stats.Messages < 0 ||
		snap.Stats.Delivered < 0 || snap.Stats.Quarantined < 0 || snap.Stats.Rejected < 0 ||
		snap.Stats.Unaligned < 0 || snap.Stats.RejectedBudget < 0 || snap.Stats.RejectedPaused < 0 ||
		snap.Stats.Comparisons < 0 || snap.Stats.TotalLookups < 0 || snap.Stats.RejectedRepeats < 0 {
		return ErrBadSnapshot
	}

	cfg := snap.Config
	domains := make(map[string]*domainEntry, len(snap.Domains))
	for _, stored := range snap.Domains {
		domain := normalizeMailDomain(stored.View.Domain)
		if !validMailDomain(domain) {
			return ErrBadSnapshot
		}
		if _, exists := domains[domain]; exists {
			return ErrBadSnapshot
		}

		disposition := stored.View.Disposition
		if disposition == "" {
			disposition = stored.Policy.Disposition
		}
		alignment := stored.View.Alignment
		if alignment == "" {
			alignment = stored.Policy.Alignment
		}
		if !validDisposition(disposition) || !validAlignment(alignment) {
			return ErrBadSnapshot
		}

		status := stored.View.Status
		if status == "" {
			status = DomainActive
		}
		if !validDomainStatus(status) {
			return ErrBadSnapshot
		}
		if stored.View.Messages < 0 || stored.KeyRotations < 0 || stored.Delivered < 0 ||
			stored.Quarantined < 0 || stored.Rejected < 0 {
			return ErrBadSnapshot
		}

		keyGeneration := stored.KeyGeneration
		if keyGeneration <= 0 {
			keyGeneration = 1
		}
		if stored.KeyRotations != keyGeneration-1 {
			return ErrBadSnapshot
		}
		dkimKeys := stored.View.DKIMKeys
		if dkimKeys <= 0 {
			dkimKeys = 1
		}
		if dkimKeys > cfg.MaxDKIMKeysPerDomain {
			dkimKeys = cfg.MaxDKIMKeysPerDomain
		}

		domains[domain] = &domainEntry{
			view: DomainView{
				Domain:      domain,
				Disposition: disposition,
				Alignment:   alignment,
				Status:      status,
				DKIMKeys:    dkimKeys,
				Messages:    stored.View.Messages,
			},
			keyGeneration: keyGeneration,
			keyRotations:  stored.KeyRotations,
			delivered:     stored.Delivered,
			quarantined:   stored.Quarantined,
			rejected:      stored.Rejected,
		}
	}
	messages := make(map[string]*messageEntry, len(snap.Messages))
	messageCounts := make(map[string]int, len(domains))
	messageActions := make(map[string][3]int, len(domains))
	for _, stored := range snap.Messages {
		evidence := stored.Evidence
		messageID := strings.TrimSpace(evidence.MessageID)
		if messageID == "" {
			return ErrBadSnapshot
		}
		if _, exists := messages[messageID]; exists {
			return ErrBadSnapshot
		}
		headerDomain := normalizeMailDomain(evidence.HeaderDomain)
		domain, ok := domains[headerDomain]
		if !ok {
			return ErrBadSnapshot
		}
		if evidence.FromCount < 0 || evidence.Lookups < 0 {
			return ErrBadSnapshot
		}

		evidence.MessageID = messageID
		evidence.EnvelopeDomain = normalizeMailDomain(evidence.EnvelopeDomain)
		evidence.HeaderDomain = headerDomain
		evidence.DKIMDomain = normalizeMailDomain(evidence.DKIMDomain)
		evidence.SPFResult = strings.TrimSpace(evidence.SPFResult)
		evidence.DKIMResult = strings.TrimSpace(evidence.DKIMResult)

		evaluated := stored.Evaluated || stored.Verdict.Applied
		verdict := stored.Verdict
		if verdict.Action != "" && !validAction(verdict.Action) {
			return ErrBadSnapshot
		}
		if evaluated {
			if !validAction(verdict.Action) {
				return ErrBadSnapshot
			}
			verdict.MessageID = messageID
			verdict.Domain = headerDomain
			verdict.Applied = true
		} else {
			verdict = Verdict{}
		}

		keyGeneration := stored.KeyGeneration
		if keyGeneration <= 0 {
			if domain.keyRotations > 0 {
				keyGeneration = -1
			} else {
				keyGeneration = domain.keyGeneration
			}
		}
		if keyGeneration > domain.keyGeneration {
			return ErrBadSnapshot
		}

		messages[messageID] = &messageEntry{
			evidence:      evidence,
			verdict:       verdict,
			evaluated:     evaluated,
			keyGeneration: keyGeneration,
		}
		messageCounts[headerDomain]++
		if evaluated {
			counts := messageActions[headerDomain]
			switch verdict.Action {
			case ActionDeliver:
				counts[0]++
			case ActionQuarantine:
				counts[1]++
			case ActionReject:
				counts[2]++
			}
			messageActions[headerDomain] = counts
		}
	}
	stats := snap.Stats
	activeDomains := 0
	totalDelivered := 0
	totalQuarantined := 0
	totalRejected := 0
	for domain, entry := range domains {
		entry.view.Messages = messageCounts[domain]
		if counts := messageActions[domain]; counts[0] > entry.delivered {
			entry.delivered = counts[0]
		}
		if counts := messageActions[domain]; counts[1] > entry.quarantined {
			entry.quarantined = counts[1]
		}
		if counts := messageActions[domain]; counts[2] > entry.rejected {
			entry.rejected = counts[2]
		}
		if entry.view.Status == DomainActive {
			activeDomains++
		}
		totalDelivered += entry.delivered
		totalQuarantined += entry.quarantined
		totalRejected += entry.rejected
	}

	stats.Domains = len(domains)
	stats.ActiveDomains = activeDomains
	stats.Messages = len(messages)
	if stats.Delivered < totalDelivered {
		stats.Delivered = totalDelivered
	}
	if stats.Quarantined < totalQuarantined {
		stats.Quarantined = totalQuarantined
	}
	if stats.Rejected < totalRejected {
		stats.Rejected = totalRejected
	}
	totalLookups := 0
	for _, entry := range messages {
		totalLookups += entry.evidence.Lookups
	}
	if stats.TotalLookups < totalLookups {
		stats.TotalLookups = totalLookups
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if mailSnapshotRegresses(a.domains, a.messages, a.seq, snap.Seq, domains, messages) {
		return ErrBadSnapshot
	}
	a.cfg = cfg
	a.seq = snap.Seq
	a.domains = domains
	a.messages = messages
	a.stats = stats
	return nil
}

// mailSnapshotRegresses reports whether installing the incoming snapshot
// would forget a verdict, key generation, or sequence that the live arbiter
// has already committed. Restore must never go backwards.
func mailSnapshotRegresses(currentDomains map[string]*domainEntry, currentMessages map[string]*messageEntry, currentSeq uint64, incomingSeq uint64, incomingDomains map[string]*domainEntry, incomingMessages map[string]*messageEntry) bool {
	if currentSeq != 0 && incomingSeq < currentSeq {
		return true
	}

	for domain, current := range currentDomains {
		incoming, ok := incomingDomains[domain]
		if !ok {
			return true
		}
		if incoming.keyGeneration < current.keyGeneration ||
			incoming.keyRotations < current.keyRotations {
			return true
		}
	}

	for messageID, current := range currentMessages {
		incoming, ok := incomingMessages[messageID]
		if !ok {
			return true
		}
		if incoming.keyGeneration != current.keyGeneration ||
			incoming.evidence != current.evidence {
			return true
		}
		if current.evaluated {
			if !incoming.evaluated || incoming.verdict != current.verdict {
				return true
			}
		}
	}
	return false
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
	Evidence      MailEvidence
	Verdict       Verdict
	Evaluated     bool
	KeyGeneration int
}

// marshalMailSnapshot encodes a snapshot.
func marshalMailSnapshot(snap mailSnapshot) ([]byte, error) {
	return json.Marshal(snap)
}

// validMailAuthConfig reports whether the bounds are usable.
func validMailAuthConfig(cfg MailAuthConfig) bool {
	return cfg.MaxDomains > 0 && cfg.MaxMessages > 0 && cfg.MaxLookupsPerMessage > 0 && cfg.MaxDKIMKeysPerDomain > 0
}

// normalizeMailDomain canonicalizes a domain used as a map key and in
// alignment checks.
func normalizeMailDomain(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = strings.TrimRight(name, ".")
	for index := 0; index < len(name); index++ {
		if name[index] >= 'A' && name[index] <= 'Z' {
			return strings.ToLower(name)
		}
	}
	return name
}

// validMailDomain rejects empty or structurally broken domain names while
// accepting single-label names used by tests and lab environments.
func validMailDomain(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return false
	}
	for index := 0; index < len(name); index++ {
		switch name[index] {
		case ' ', '\t', '\r', '\n', '/', '\\':
			return false
		}
	}
	return true
}

func validDisposition(disposition string) bool {
	switch disposition {
	case DispositionNone, DispositionQuarantine, DispositionReject:
		return true
	}
	return false
}

func validAlignment(alignment string) bool {
	return alignment == AlignmentRelaxed || alignment == AlignmentStrict
}

func validDomainStatus(status string) bool {
	return status == DomainActive || status == DomainPaused
}

func validAction(action string) bool {
	switch action {
	case ActionDeliver, ActionQuarantine, ActionReject:
		return true
	}
	return false
}

func actionForDisposition(disposition string) string {
	switch disposition {
	case DispositionNone:
		return ActionDeliver
	case DispositionQuarantine:
		return ActionQuarantine
	case DispositionReject:
		return ActionReject
	}
	return ""
}

func isMailPass(result string) bool {
	return strings.EqualFold(strings.TrimSpace(result), "pass")
}

// mailDomainsAligned compares an authenticated domain with the single header
// domain. Strict alignment uses exact equality; relaxed alignment also admits
// proper label-boundary subdomains in either direction.
func mailDomainsAligned(authenticatedDomain, headerDomain, alignment string) bool {
	authenticatedDomain = normalizeMailDomain(authenticatedDomain)
	headerDomain = normalizeMailDomain(headerDomain)
	if authenticatedDomain == "" || headerDomain == "" {
		return false
	}
	if authenticatedDomain == headerDomain {
		return true
	}
	if alignment == AlignmentStrict {
		return false
	}
	return strings.HasSuffix(authenticatedDomain, "."+headerDomain) ||
		strings.HasSuffix(headerDomain, "."+authenticatedDomain)
}

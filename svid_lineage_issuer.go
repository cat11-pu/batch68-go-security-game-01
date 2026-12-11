package task

import (
	"errors"
	"sort"
	"strconv"
	"sync"
)

// Errors reported by the lineage issuer.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrDomainExists     = errors.New("trust domain already open")
	ErrDomainUnknown    = errors.New("trust domain not found")
	ErrDomainClosed     = errors.New("trust domain closed")
	ErrDomainCap        = errors.New("trust domain capacity exhausted")
	ErrEvidenceUnknown  = errors.New("attestation evidence not found")
	ErrEvidenceRedeemed = errors.New("attestation evidence already redeemed")
	ErrEvidenceExpired  = errors.New("attestation evidence expired")
	ErrEvidenceCap      = errors.New("attestation evidence capacity exhausted")
	ErrLineageCap       = errors.New("lineage capacity exhausted")
	ErrLineageDepth     = errors.New("lineage depth exhausted")
	ErrSVIDUnknown      = errors.New("identity document not found")
	ErrSVIDSuperseded   = errors.New("identity document superseded by a renewal")
	ErrSVIDRevoked      = errors.New("identity document revoked")
	ErrSVIDExpired      = errors.New("identity document expired")
	ErrBundleStale      = errors.New("trust bundle version is stale")
	ErrPeerUnknown      = errors.New("federated peer not found")
	ErrPeerExists       = errors.New("federated peer already recorded")
	ErrPeerWithdrawn    = errors.New("federated peer withdrawn")
	ErrBadIssuance      = errors.New("malformed issuance state")
)

// Trust domain, evidence, identity document and peer states kept by the issuer.
const (
	DomainOpen       = "open"
	DomainClosed     = "closed"
	EvidenceAttested = "attested"
	EvidenceRedeemed = "redeemed"
	EvidenceExpired  = "expired"
	SVIDCurrent      = "current"
	SVIDSuperseded   = "superseded"
	SVIDRevoked      = "revoked"
	SVIDExpired      = "expired"
	PeerFederated    = "federated"
	PeerWithdrawn    = "withdrawn"
)

const invalidRecord = uint32(^uint32(0))

// IssuanceLimits bounds one lineage issuer. MaxEvidence is the global number
// of attestation tickets, MaxSVIDsPerLineage the documents one lineage may
// carry, MaxLineageDepth the longest renewal chain, and MaxLeaseTTL the longest
// evidence or document lifetime the issuer accepts.
type IssuanceLimits struct {
	MaxDomains         int
	MaxEvidence        int
	MaxSVIDsPerLineage int
	MaxLineageDepth    int
	MaxLeaseTTL        int
}

// DomainView is the externally visible state of one trust domain.
type DomainView struct {
	Name          string
	BundleVersion uint64
	State         string
	SVIDs         int
}

// EvidenceView is the externally visible state of one attestation ticket.
type EvidenceView struct {
	TicketID     string
	Domain       string
	Selector     string
	State        string
	RemainingTTL int
}

// SVIDView is the externally visible state of one identity document. Depth is
// the position of the document in its renewal lineage.
type SVIDView struct {
	SVIDID        string
	Domain        string
	LineageID     string
	ParentID      string
	Depth         int
	BundleVersion uint64
	State         string
	RemainingTTL  int
}

// SVIDClaim is the workload identity carried by a verifiable document.
type SVIDClaim struct {
	SVIDID        string
	Domain        string
	LineageID     string
	Depth         int
	BundleVersion uint64
	Valid         bool
}

// PeerBundleView is the externally visible state of one federated peer.
type PeerBundleView struct {
	Peer          string
	Domain        string
	BundleVersion uint64
	State         string
}

type domainEntry struct {
	view DomainView
}

type evidenceEntry struct {
	ticketID string
	domain   uint32
	selector string
	state    string
	expires  int
	leaseTTL int
}

type svidEntry struct {
	svidID        string
	domain        uint32
	lineage       uint32
	parent        uint32
	child         uint32
	depth         int
	bundleVersion uint64
	state         string
	expires       int
	leaseTTL      int
}

type lineageEntry struct {
	id      string
	current uint32
	count   int
	revoked bool
}

// SVIDLineageIssuer turns single-use attestation evidence into lineage-scoped
// identity documents. A renewal supersedes its parent, and every document is
// valid only while its bundle version remains current.
type SVIDLineageIssuer struct {
	limits      IssuanceLimits
	mu          sync.Mutex
	seq         uint64
	clock       int
	domains     []domainEntry
	domainIndex map[string]uint32
	evidences   *recordSlab[evidenceEntry]
	evidenceIDs *idIndex
	svids       *recordSlab[svidEntry]
	svidIDs     *idIndex
	lineages    *recordSlab[lineageEntry]
	peers       map[string]PeerBundleView
}

// NewSVIDLineageIssuer builds an empty issuer with the given bounds.
func NewSVIDLineageIssuer(limits IssuanceLimits) *SVIDLineageIssuer {
	return &SVIDLineageIssuer{
		limits:      limits,
		domains:     make([]domainEntry, 0, max(1, limits.MaxDomains)),
		domainIndex: make(map[string]uint32, max(1, limits.MaxDomains)),
		evidences:   newRecordSlab[evidenceEntry](4096),
		evidenceIDs: newIDIndex(limits.MaxEvidence),
		svids:       newRecordSlab[svidEntry](4096),
		svidIDs:     newIDIndex(64),
		lineages:    newRecordSlab[lineageEntry](4096),
		peers:       make(map[string]PeerBundleView),
	}
}

// ApplyLimits replaces the bounds of the issuer. Every bound must be positive;
// a rejected update leaves the previous bounds in place.
func (i *SVIDLineageIssuer) ApplyLimits(limits IssuanceLimits) error {
	if !validIssuanceLimits(limits) {
		return ErrInvalidArgument
	}
	i.mu.Lock()
	i.limits = limits
	i.mu.Unlock()
	return nil
}

// Limits returns the bounds the issuer was built with.
func (i *SVIDLineageIssuer) Limits() IssuanceLimits {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.limits
}

// OpenDomain opens one trust domain at bundle version one.
func (i *SVIDLineageIssuer) OpenDomain(name string) (DomainView, error) {
	if name == "" {
		return DomainView{}, ErrInvalidArgument
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if position, exists := i.domainIndex[name]; exists {
		return i.domains[position].view, ErrDomainExists
	}
	if len(i.domains) >= i.limits.MaxDomains {
		return DomainView{}, ErrDomainCap
	}
	view := DomainView{Name: name, BundleVersion: 1, State: DomainOpen}
	position := uint32(len(i.domains))
	i.domains = append(i.domains, domainEntry{view: view})
	i.domainIndex[name] = position
	return view, nil
}

// DomainOf returns the public view of one trust domain.
func (i *SVIDLineageIssuer) DomainOf(name string) (DomainView, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	position, exists := i.domainIndex[name]
	if !exists {
		return DomainView{}, false
	}
	return i.domains[position].view, true
}

// Domains lists every open trust domain in name order.
func (i *SVIDLineageIssuer) Domains() []DomainView {
	i.mu.Lock()
	defer i.mu.Unlock()
	names := make([]string, 0, len(i.domains))
	for _, domain := range i.domains {
		if domain.view.State == DomainOpen {
			names = append(names, domain.view.Name)
		}
	}
	sort.Strings(names)
	domains := make([]DomainView, 0, len(names))
	for _, name := range names {
		domains = append(domains, i.domains[i.domainIndex[name]].view)
	}
	return domains
}

// CloseDomain closes one trust domain and blocks new evidence and documents.
func (i *SVIDLineageIssuer) CloseDomain(name string) (DomainView, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	position, exists := i.domainIndex[name]
	if !exists {
		return DomainView{}, ErrDomainUnknown
	}
	domain := &i.domains[position]
	if domain.view.State == DomainClosed {
		return domain.view, ErrDomainClosed
	}
	domain.view.State = DomainClosed
	return domain.view, nil
}

// PublishBundle advances the bundle version of one trust domain. Documents
// issued under older versions become stale.
func (i *SVIDLineageIssuer) PublishBundle(name string) (DomainView, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	position, exists := i.domainIndex[name]
	if !exists {
		return DomainView{}, ErrDomainUnknown
	}
	domain := &i.domains[position]
	domain.view.BundleVersion++
	return domain.view, nil
}

// Attest records one single-use attestation ticket for a workload selector.
func (i *SVIDLineageIssuer) Attest(domainName, selector string, ttl int) (EvidenceView, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if selector == "" || ttl <= 0 || ttl > i.limits.MaxLeaseTTL {
		return EvidenceView{}, ErrInvalidArgument
	}
	domainPosition, exists := i.domainIndex[domainName]
	if !exists {
		return EvidenceView{}, ErrDomainUnknown
	}
	domain := &i.domains[domainPosition]
	if domain.view.State != DomainOpen {
		return EvidenceView{}, ErrDomainClosed
	}
	if i.evidences.len() >= i.limits.MaxEvidence {
		return EvidenceView{}, ErrEvidenceCap
	}
	ticketID := i.nextIdentifier("evidence-")
	position := i.evidences.append(evidenceEntry{
		ticketID: ticketID,
		domain:   domainPosition,
		selector: selector,
		state:    EvidenceAttested,
		expires:  i.clock + ttl,
		leaseTTL: ttl,
	})
	i.evidenceIDs.add(hashIdentifier(ticketID), position)
	return i.evidenceViewLocked(position), nil
}

// EvidenceOf returns the public view of one attestation ticket.
func (i *SVIDLineageIssuer) EvidenceOf(ticketID string) (EvidenceView, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	position, _, ok := i.evidenceByIDLocked(ticketID)
	if !ok {
		return EvidenceView{}, false
	}
	return i.evidenceViewLocked(position), true
}

// RedeemEvidence consumes one attestation ticket and issues a root identity
// document bound to the domain's current bundle version.
func (i *SVIDLineageIssuer) RedeemEvidence(ticketID string) (SVIDView, error) {
	if ticketID == "" {
		return SVIDView{}, ErrEvidenceUnknown
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	_, evidence, ok := i.evidenceByIDLocked(ticketID)
	if !ok {
		return SVIDView{}, ErrEvidenceUnknown
	}
	if evidence.state == EvidenceRedeemed {
		return SVIDView{}, ErrEvidenceRedeemed
	}
	if evidence.state == EvidenceExpired || i.clock >= evidence.expires {
		evidence.state = EvidenceExpired
		return SVIDView{}, ErrEvidenceExpired
	}
	domainPosition := evidence.domain
	if int(domainPosition) >= len(i.domains) {
		return SVIDView{}, ErrDomainUnknown
	}
	domain := &i.domains[domainPosition]
	if domain.view.State != DomainOpen {
		return SVIDView{}, ErrDomainClosed
	}

	// The consumption marker and root issuance are committed in the same
	// critical section, so concurrent redemptions of one ticket cannot both
	// observe an attested ticket.
	evidence.state = EvidenceRedeemed
	lineageID := i.nextIdentifier("lineage-")
	lineagePosition := i.lineages.append(lineageEntry{
		id:      lineageID,
		current: invalidRecord,
		count:   1,
	})

	svidID := i.nextIdentifier("svid-")
	svidPosition := i.svids.append(svidEntry{
		svidID:        svidID,
		domain:        domainPosition,
		lineage:       lineagePosition,
		parent:        invalidRecord,
		child:         invalidRecord,
		depth:         0,
		bundleVersion: domain.view.BundleVersion,
		state:         SVIDCurrent,
		expires:       evidence.expires,
		leaseTTL:      evidence.leaseTTL,
	})
	i.svidIDs.add(hashIdentifier(svidID), svidPosition)
	i.lineages.at(lineagePosition).current = svidPosition
	domain.view.SVIDs++
	return i.svidViewLocked(svidPosition), nil
}

// RenewSVID issues one child document in the same lineage. The parent becomes
// superseded, so only the newest document of a lineage can verify.
func (i *SVIDLineageIssuer) RenewSVID(svidID string) (SVIDView, error) {
	if svidID == "" {
		return SVIDView{}, ErrSVIDUnknown
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	parentPosition, parent, ok := i.svidByIDLocked(svidID)
	if !ok {
		return SVIDView{}, ErrSVIDUnknown
	}
	lineage := i.lineages.at(parent.lineage)
	if lineage.revoked || parent.state == SVIDRevoked {
		return SVIDView{}, ErrSVIDRevoked
	}
	if lineage.current != parentPosition || parent.state == SVIDSuperseded {
		return SVIDView{}, ErrSVIDSuperseded
	}
	if parent.state == SVIDExpired || i.clock >= parent.expires {
		parent.state = SVIDExpired
		return SVIDView{}, ErrSVIDExpired
	}
	if parent.state != SVIDCurrent {
		return SVIDView{}, ErrSVIDSuperseded
	}
	if int(parent.domain) >= len(i.domains) {
		return SVIDView{}, ErrDomainUnknown
	}
	domain := &i.domains[parent.domain]
	if domain.view.State != DomainOpen {
		return SVIDView{}, ErrDomainClosed
	}
	if parent.depth+1 > i.limits.MaxLineageDepth {
		return SVIDView{}, ErrLineageDepth
	}
	if lineage.count >= i.limits.MaxSVIDsPerLineage {
		return SVIDView{}, ErrLineageCap
	}

	leaseTTL := parent.leaseTTL
	if leaseTTL <= 0 || leaseTTL > i.limits.MaxLeaseTTL {
		leaseTTL = i.limits.MaxLeaseTTL
	}
	childPosition := uint32(i.svids.len())
	parent.state = SVIDSuperseded
	parent.child = childPosition
	childID := i.nextIdentifier("svid-")
	i.svids.append(svidEntry{
		svidID:        childID,
		domain:        parent.domain,
		lineage:       parent.lineage,
		parent:        parentPosition,
		child:         invalidRecord,
		depth:         parent.depth + 1,
		bundleVersion: domain.view.BundleVersion,
		state:         SVIDCurrent,
		expires:       i.clock + leaseTTL,
		leaseTTL:      leaseTTL,
	})
	i.svidIDs.add(hashIdentifier(childID), childPosition)
	lineage.current = childPosition
	lineage.count++
	domain.view.SVIDs++
	return i.svidViewLocked(childPosition), nil
}

// VerifySVID verifies one identity document against its lineage, expiry and
// the current bundle version of its trust domain.
func (i *SVIDLineageIssuer) VerifySVID(svidID string) (SVIDClaim, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	position, _, ok := i.svidByIDLocked(svidID)
	if !ok {
		return SVIDClaim{}, ErrSVIDUnknown
	}
	if err := i.validateCurrentLocked(position); err != nil {
		return SVIDClaim{}, err
	}
	document := i.svids.at(position)
	domain := &i.domains[document.domain]
	lineage := i.lineages.at(document.lineage)
	return SVIDClaim{
		SVIDID:        document.svidID,
		Domain:        domain.view.Name,
		LineageID:     lineage.id,
		Depth:         document.depth,
		BundleVersion: document.bundleVersion,
		Valid:         true,
	}, nil
}

// SVIDOf returns the public view of one identity document.
func (i *SVIDLineageIssuer) SVIDOf(svidID string) (SVIDView, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	position, _, ok := i.svidByIDLocked(svidID)
	if !ok {
		return SVIDView{}, false
	}
	return i.svidViewLocked(position), true
}

func (i *SVIDLineageIssuer) validateCurrentLocked(position uint32) error {
	document := i.svids.at(position)
	lineage := i.lineages.at(document.lineage)
	if lineage.revoked || document.state == SVIDRevoked {
		return ErrSVIDRevoked
	}
	if document.state == SVIDSuperseded || lineage.current != position {
		return ErrSVIDSuperseded
	}
	if document.state == SVIDExpired || i.clock >= document.expires {
		document.state = SVIDExpired
		return ErrSVIDExpired
	}
	if int(document.domain) >= len(i.domains) {
		return ErrDomainUnknown
	}
	domain := &i.domains[document.domain]
	if document.bundleVersion != domain.view.BundleVersion {
		return ErrBundleStale
	}
	return nil
}

func (i *SVIDLineageIssuer) nextIdentifier(prefix string) string {
	i.seq++
	return prefix + strconv.FormatUint(i.seq, 10)
}

func (i *SVIDLineageIssuer) evidenceByIDLocked(ticketID string) (uint32, *evidenceEntry, bool) {
	hash := hashIdentifier(ticketID)
	position, ok := i.evidenceIDs.lookup(hash, func(candidate uint32) bool {
		return i.evidences.at(candidate).ticketID == ticketID
	})
	if !ok {
		return 0, nil, false
	}
	return position, i.evidences.at(position), true
}

func (i *SVIDLineageIssuer) svidByIDLocked(svidID string) (uint32, *svidEntry, bool) {
	hash := hashIdentifier(svidID)
	position, ok := i.svidIDs.lookup(hash, func(candidate uint32) bool {
		return i.svids.at(candidate).svidID == svidID
	})
	if !ok {
		return 0, nil, false
	}
	return position, i.svids.at(position), true
}

func (i *SVIDLineageIssuer) evidenceViewLocked(position uint32) EvidenceView {
	evidence := i.evidences.at(position)
	domainName := ""
	if int(evidence.domain) < len(i.domains) {
		domainName = i.domains[evidence.domain].view.Name
	}
	return EvidenceView{
		TicketID:     evidence.ticketID,
		Domain:       domainName,
		Selector:     evidence.selector,
		State:        evidence.state,
		RemainingTTL: remainingTTL(i.clock, evidence.expires),
	}
}

func (i *SVIDLineageIssuer) svidViewLocked(position uint32) SVIDView {
	document := i.svids.at(position)
	domainName := ""
	if int(document.domain) < len(i.domains) {
		domainName = i.domains[document.domain].view.Name
	}
	lineageID := ""
	if int(document.lineage) < i.lineages.len() {
		lineageID = i.lineages.at(document.lineage).id
	}
	parentID := ""
	if document.parent != invalidRecord && int(document.parent) < i.svids.len() {
		parentID = i.svids.at(document.parent).svidID
	}
	return SVIDView{
		SVIDID:        document.svidID,
		Domain:        domainName,
		LineageID:     lineageID,
		ParentID:      parentID,
		Depth:         document.depth,
		BundleVersion: document.bundleVersion,
		State:         document.state,
		RemainingTTL:  remainingTTL(i.clock, document.expires),
	}
}

func remainingTTL(clock, expires int) int {
	remaining := expires - clock
	if remaining < 0 {
		return 0
	}
	return remaining
}

// validIssuanceLimits reports whether the bounds are usable.
func validIssuanceLimits(limits IssuanceLimits) bool {
	return limits.MaxDomains > 0 &&
		limits.MaxEvidence > 0 &&
		limits.MaxSVIDsPerLineage > 0 &&
		limits.MaxLineageDepth > 0 &&
		limits.MaxLeaseTTL > 0
}

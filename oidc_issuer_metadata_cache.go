package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"sync"
)

// Errors reported by the discovery directory.
var (
	ErrInvalidArgument   = errors.New("invalid argument")
	ErrIssuerUnknown     = errors.New("issuer not admitted")
	ErrIssuerExists      = errors.New("issuer already admitted")
	ErrIssuerRetracted   = errors.New("issuer retracted")
	ErrIssuerCap         = errors.New("issuer capacity exhausted")
	ErrMetadataMissing   = errors.New("issuer metadata not published")
	ErrMetadataExpired   = errors.New("issuer metadata expired")
	ErrRefreshInFlight   = errors.New("metadata refresh already in flight")
	ErrRefreshSuperseded = errors.New("metadata refresh superseded")
	ErrLeaseUnknown      = errors.New("refresh lease not found")
	ErrLeaseClosed       = errors.New("refresh lease already closed")
	ErrLeaseCap          = errors.New("refresh lease capacity exhausted")
	ErrBadDirectory      = errors.New("malformed discovery directory")
)

// Entry, lease and freshness states kept by the directory.
const (
	EntryRegistered = "registered"
	EntryWarm       = "warm"
	EntryStale      = "stale"
	EntryExpired    = "expired"
	EntryRetracted  = "retracted"

	LeaseHeld       = "held"
	LeaseCommitted  = "committed"
	LeaseAbandoned  = "abandoned"
	LeaseSuperseded = "superseded"

	FreshnessFresh = "fresh"
	FreshnessStale = "stale"
)

// Policy bounds one discovery directory. FreshTicks and StaleGraceTicks are
// logical tick windows; MaxMetadataChecks is the number of generation records
// one resolution may inspect.
type Policy struct {
	FreshTicks        int
	StaleGraceTicks   int
	MaxIssuers        int
	MaxRefreshLeases  int
	MaxMetadataChecks int
}

// Document is one published issuer metadata document.
type Document struct {
	Issuer       string
	Audience     string
	Version      int
	JWKSURI      string
	AuthEndpoint string
	PublishedAt  int
}

// EntryView reports the observable state of one issuer entry.
type EntryView struct {
	Issuer      string
	Audience    string
	State       string
	Version     int
	PublishedAt int
}

// RefreshLease is one held metadata refresh generation.
type RefreshLease struct {
	ID              string
	Issuer          string
	ObservedVersion int
	State           string
	AcquiredAt      int
}

// Resolution is the outcome of one metadata lookup.
type Resolution struct {
	Document  Document
	Freshness string
	AgeTicks  int
	Checks    int
}

// DirectoryStats counts the activity of one directory.
type DirectoryStats struct {
	Issuers        int
	Warm           int
	Stale          int
	Expired        int
	Retracted      int
	Refreshes      int
	Resolves       int
	Rejections     int
	Coalesced      int
	Abandoned      int
	MetadataChecks int
}

// issuerEntry keeps one current generation in compact form. The issuer name is
// the map key, and entry state is derived from the logical clock so a clock
// advance can never leave a cached "fresh" state behind.
type issuerEntry struct {
	audience     string
	version      int
	publishedAt  int
	jwksURI      string
	authEndpoint string
	retracted    bool
}

func (e *issuerEntry) hasDocument() bool {
	return e.version > 0
}

func (e *issuerEntry) state(policy Policy, now int) string {
	if e.retracted {
		return EntryRetracted
	}
	if !e.hasDocument() {
		return EntryRegistered
	}
	return classifyState(policy, now-e.publishedAt)
}

func (e *issuerEntry) view(issuer string, policy Policy, now int) EntryView {
	return EntryView{
		Issuer:      issuer,
		Audience:    e.audience,
		State:       e.state(policy, now),
		Version:     e.version,
		PublishedAt: e.publishedAt,
	}
}

func (e *issuerEntry) document(issuer string) Document {
	if !e.hasDocument() {
		return Document{}
	}
	return Document{
		Issuer:       issuer,
		Audience:     e.audience,
		Version:      e.version,
		JWKSURI:      e.jwksURI,
		AuthEndpoint: e.authEndpoint,
		PublishedAt:  e.publishedAt,
	}
}

// leaseEntry is one metadata refresh lease.
type leaseEntry struct {
	lease RefreshLease
}

// DiscoveryDirectory caches versioned issuer metadata and coalesces refreshes.
type DiscoveryDirectory struct {
	policy    Policy
	mu        sync.Mutex
	now       int
	seq       uint64
	issuers   map[string]*issuerEntry
	leases    map[string]*leaseEntry
	active    map[string]string
	audiences map[string]*audienceIndex
	stats     DirectoryStats
}

type audienceIndex struct {
	issuers []string
}

// NewDiscoveryDirectory builds an empty directory with the given policy.
func NewDiscoveryDirectory(policy Policy) *DiscoveryDirectory {
	return &DiscoveryDirectory{
		policy:    policy,
		issuers:   make(map[string]*issuerEntry),
		leases:    make(map[string]*leaseEntry),
		active:    make(map[string]string),
		audiences: make(map[string]*audienceIndex),
	}
}

// ApplyPolicy replaces the tick windows and capacity of the directory.
func (d *DiscoveryDirectory) ApplyPolicy(policy Policy) error {
	if !validPolicy(policy) {
		return ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	d.policy = policy
	return nil
}

// Policy returns the policy the directory was built with.
func (d *DiscoveryDirectory) Policy() Policy {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.policy
}

// AdmitIssuer admits one issuer for an audience without metadata.
func (d *DiscoveryDirectory) AdmitIssuer(issuer, audience string) (EntryView, error) {
	if issuer == "" || audience == "" {
		return EntryView{}, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if _, ok := d.issuers[issuer]; ok {
		d.stats.Rejections++
		return EntryView{}, ErrIssuerExists
	}
	if d.liveIssuerCountLocked() >= d.policy.MaxIssuers {
		d.stats.Rejections++
		return EntryView{}, ErrIssuerCap
	}

	entry := &issuerEntry{audience: audience}
	d.issuers[issuer] = entry
	d.addAudienceLocked(audience, issuer, entry)
	return entry.view(issuer, d.policy, d.now), nil
}

// PublishMetadata publishes a new metadata version for one issuer.
func (d *DiscoveryDirectory) PublishMetadata(issuer, jwksURI, authEndpoint string) (Document, error) {
	if issuer == "" || jwksURI == "" || authEndpoint == "" {
		return Document{}, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[issuer]
	if !ok {
		d.stats.Rejections++
		return Document{}, ErrIssuerUnknown
	}
	if entry.retracted {
		d.stats.Rejections++
		return Document{}, ErrIssuerRetracted
	}

	return d.publishLocked(issuer, entry, jwksURI, authEndpoint), nil
}

// AcquireRefresh takes the refresh lease of one observed metadata version.
func (d *DiscoveryDirectory) AcquireRefresh(issuer string, observedVersion int) (RefreshLease, error) {
	if issuer == "" || observedVersion < 0 {
		return RefreshLease{}, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[issuer]
	if !ok {
		d.stats.Rejections++
		return RefreshLease{}, ErrIssuerUnknown
	}
	if entry.retracted {
		d.stats.Rejections++
		return RefreshLease{}, ErrIssuerRetracted
	}
	if !entry.hasDocument() {
		d.stats.Rejections++
		return RefreshLease{}, ErrMetadataMissing
	}
	if observedVersion < entry.version {
		d.stats.Rejections++
		return RefreshLease{}, ErrRefreshSuperseded
	}
	if observedVersion > entry.version {
		d.stats.Rejections++
		return RefreshLease{}, ErrInvalidArgument
	}
	if _, ok := d.active[issuer]; ok {
		d.stats.Coalesced++
		d.stats.Rejections++
		return RefreshLease{}, ErrRefreshInFlight
	}
	if len(d.active) >= d.policy.MaxRefreshLeases {
		d.stats.Rejections++
		return RefreshLease{}, ErrLeaseCap
	}

	lease := RefreshLease{
		ID:              d.nextLeaseIDLocked(),
		Issuer:          issuer,
		ObservedVersion: observedVersion,
		State:           LeaseHeld,
		AcquiredAt:      d.now,
	}
	d.leases[lease.ID] = &leaseEntry{lease: lease}
	d.active[issuer] = lease.ID
	return lease, nil
}

// CommitRefresh publishes metadata through one held refresh lease.
func (d *DiscoveryDirectory) CommitRefresh(leaseID, jwksURI string) (Document, error) {
	if leaseID == "" || jwksURI == "" {
		return Document{}, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	stored, ok := d.leases[leaseID]
	if !ok {
		d.stats.Rejections++
		return Document{}, ErrLeaseUnknown
	}
	entry, ok := d.issuers[stored.lease.Issuer]
	if !ok {
		d.stats.Rejections++
		return Document{}, ErrIssuerUnknown
	}
	if entry.retracted {
		d.stats.Rejections++
		return Document{}, ErrIssuerRetracted
	}
	if stored.lease.State == LeaseSuperseded {
		d.stats.Rejections++
		return Document{}, ErrRefreshSuperseded
	}
	if stored.lease.State != LeaseHeld {
		d.stats.Rejections++
		return Document{}, ErrLeaseClosed
	}
	if activeID, ok := d.active[stored.lease.Issuer]; !ok || activeID != leaseID {
		stored.lease.State = LeaseSuperseded
		delete(d.active, stored.lease.Issuer)
		d.stats.Rejections++
		return Document{}, ErrRefreshSuperseded
	}
	if !entry.hasDocument() {
		d.stats.Rejections++
		return Document{}, ErrMetadataMissing
	}
	if stored.lease.ObservedVersion != entry.version {
		stored.lease.State = LeaseSuperseded
		delete(d.active, stored.lease.Issuer)
		d.stats.Rejections++
		return Document{}, ErrRefreshSuperseded
	}

	authEndpoint := entry.authEndpoint
	delete(d.active, stored.lease.Issuer)
	doc := d.publishLocked(stored.lease.Issuer, entry, jwksURI, authEndpoint)
	stored.lease.State = LeaseCommitted
	d.stats.Refreshes++
	return doc, nil
}

// AbandonRefresh releases one held refresh lease without publishing.
func (d *DiscoveryDirectory) AbandonRefresh(leaseID string) error {
	if leaseID == "" {
		return ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	stored, ok := d.leases[leaseID]
	if !ok {
		d.stats.Rejections++
		return ErrLeaseUnknown
	}
	if stored.lease.State != LeaseHeld {
		d.stats.Rejections++
		return ErrLeaseClosed
	}

	stored.lease.State = LeaseAbandoned
	if activeID, ok := d.active[stored.lease.Issuer]; ok && activeID == leaseID {
		delete(d.active, stored.lease.Issuer)
	}
	d.stats.Abandoned++
	return nil
}

// Resolve returns the metadata document one issuer currently serves.
func (d *DiscoveryDirectory) Resolve(issuer string) (Resolution, error) {
	if issuer == "" {
		return Resolution{}, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[issuer]
	if !ok {
		d.stats.Rejections++
		return Resolution{}, ErrIssuerUnknown
	}
	if entry.retracted {
		d.stats.Rejections++
		return Resolution{}, ErrIssuerRetracted
	}
	if !entry.hasDocument() {
		d.stats.Rejections++
		return Resolution{}, ErrMetadataMissing
	}

	age := d.now - entry.publishedAt
	freshness, state := d.classifyLocked(age)
	d.stats.MetadataChecks++
	if state == EntryExpired {
		d.stats.Rejections++
		return Resolution{}, ErrMetadataExpired
	}

	d.stats.Resolves++
	return Resolution{
		Document:  entry.document(issuer),
		Freshness: freshness,
		AgeTicks:  age,
		Checks:    1,
	}, nil
}

// AdvanceTicks moves the logical clock forward.
func (d *DiscoveryDirectory) AdvanceTicks(ticks int) error {
	if ticks < 0 {
		return ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if ticks > int(^uint(0)>>1)-d.now {
		return ErrInvalidArgument
	}
	d.now += ticks
	return nil
}

// Now reports the current logical tick.
func (d *DiscoveryDirectory) Now() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.now
}

// RetractIssuer retracts one issuer and cancels every held refresh lease.
func (d *DiscoveryDirectory) RetractIssuer(issuer, reason string) error {
	if issuer == "" {
		return ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[issuer]
	if !ok {
		d.stats.Rejections++
		return ErrIssuerUnknown
	}
	if entry.retracted {
		d.stats.Rejections++
		return ErrIssuerRetracted
	}

	entry.retracted = true
	d.supersedeHeldLocked(issuer)
	return nil
}

// Entry returns the public view of one issuer entry.
func (d *DiscoveryDirectory) Entry(issuer string) (EntryView, bool) {
	if issuer == "" {
		return EntryView{}, false
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[issuer]
	if !ok {
		return EntryView{}, false
	}
	return entry.view(issuer, d.policy, d.now), true
}

// Entries lists every admitted issuer in ascending order.
func (d *DiscoveryDirectory) Entries() []EntryView {
	d.mu.Lock()
	defer d.mu.Unlock()

	views := make([]EntryView, 0, len(d.issuers))
	for issuer, entry := range d.issuers {
		views = append(views, entry.view(issuer, d.policy, d.now))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Issuer < views[j].Issuer })
	return views
}

// AudienceIssuers lists the issuers admitted for one audience.
func (d *DiscoveryDirectory) AudienceIssuers(audience string) ([]EntryView, error) {
	if audience == "" {
		return nil, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	indexed := d.audiences[audience]
	if indexed == nil {
		return []EntryView{}, nil
	}
	views := make([]EntryView, 0, len(indexed.issuers))
	for _, issuer := range indexed.issuers {
		entry := d.issuers[issuer]
		if entry == nil || entry.retracted {
			continue
		}
		views = append(views, entry.view(issuer, d.policy, d.now))
	}
	sort.Slice(views, func(i, j int) bool { return views[i].Issuer < views[j].Issuer })
	return views, nil
}

// Version reports the current metadata version of one issuer.
func (d *DiscoveryDirectory) Version(issuer string) (int, error) {
	if issuer == "" {
		return 0, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[issuer]
	if !ok {
		return 0, ErrIssuerUnknown
	}
	return entry.version, nil
}

// Age reports how many logical ticks passed since the last publication.
func (d *DiscoveryDirectory) Age(issuer string) (int, error) {
	if issuer == "" {
		return 0, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entry, ok := d.issuers[issuer]
	if !ok {
		return 0, ErrIssuerUnknown
	}
	if !entry.hasDocument() {
		return 0, ErrMetadataMissing
	}
	return d.now - entry.publishedAt, nil
}

// RefreshLease returns one refresh lease by its identifier.
func (d *DiscoveryDirectory) RefreshLease(leaseID string) (RefreshLease, bool) {
	if leaseID == "" {
		return RefreshLease{}, false
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	stored, ok := d.leases[leaseID]
	if !ok {
		return RefreshLease{}, false
	}
	return stored.lease, true
}

// OutstandingRefresh reports how many refresh leases one issuer holds.
func (d *DiscoveryDirectory) OutstandingRefresh(issuer string) (int, error) {
	if issuer == "" {
		return 0, ErrInvalidArgument
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if _, ok := d.issuers[issuer]; !ok {
		return 0, ErrIssuerUnknown
	}
	if _, ok := d.active[issuer]; ok {
		return 1, nil
	}
	return 0, nil
}

// ActiveRefreshLeases reports how many refresh leases are held in total.
func (d *DiscoveryDirectory) ActiveRefreshLeases() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.active)
}

// Stats reports the counters of the directory.
func (d *DiscoveryDirectory) Stats() DirectoryStats {
	d.mu.Lock()
	defer d.mu.Unlock()

	stats := d.stats
	stats.Issuers = 0
	stats.Warm = 0
	stats.Stale = 0
	stats.Expired = 0
	stats.Retracted = 0
	for _, entry := range d.issuers {
		switch entry.state(d.policy, d.now) {
		case EntryWarm:
			stats.Issuers++
			stats.Warm++
		case EntryStale:
			stats.Issuers++
			stats.Stale++
		case EntryExpired:
			stats.Issuers++
			stats.Expired++
		case EntryRegistered:
			stats.Issuers++
		case EntryRetracted:
			stats.Retracted++
		}
	}
	return stats
}

// ExportDirectory exports issuers, documents, leases, the clock and counters
// as one opaque byte string.
func (d *DiscoveryDirectory) ExportDirectory() ([]byte, error) {
	d.mu.Lock()

	issuers := make([]DirectoryIssuer, 0, len(d.issuers))
	for issuer, entry := range d.issuers {
		issuers = append(issuers, DirectoryIssuer{
			View: entry.view(issuer, d.policy, d.now),
			Doc:  entry.document(issuer),
		})
	}
	sort.Slice(issuers, func(i, j int) bool {
		return issuers[i].View.Issuer < issuers[j].View.Issuer
	})

	leases := make([]RefreshLease, 0, len(d.leases))
	for _, stored := range d.leases {
		leases = append(leases, stored.lease)
	}
	sort.Slice(leases, func(i, j int) bool { return leases[i].ID < leases[j].ID })

	stats := d.stats
	stats.Issuers = 0
	stats.Warm = 0
	stats.Stale = 0
	stats.Expired = 0
	stats.Retracted = 0
	for _, entry := range d.issuers {
		switch entry.state(d.policy, d.now) {
		case EntryWarm:
			stats.Issuers++
			stats.Warm++
		case EntryStale:
			stats.Issuers++
			stats.Stale++
		case EntryExpired:
			stats.Issuers++
			stats.Expired++
		case EntryRegistered:
			stats.Issuers++
		case EntryRetracted:
			stats.Retracted++
		}
	}

	state := directoryState{
		Policy:  d.policy,
		Now:     d.now,
		Seq:     d.seq,
		Issuers: issuers,
		Leases:  leases,
		Stats:   stats,
	}
	d.mu.Unlock()

	return encodeDirectoryState(state)
}

// LoadDirectory validates an exported directory as a whole and atomically
// replaces the current state.
func (d *DiscoveryDirectory) LoadDirectory(data []byte) error {
	state, err := decodeDirectoryState(data)
	if err != nil {
		return ErrBadDirectory
	}

	loaded, err := buildDirectory(state)
	if err != nil {
		return ErrBadDirectory
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if loaded.now < d.now {
		return ErrBadDirectory
	}
	for issuer, current := range d.issuers {
		candidate, ok := loaded.issuers[issuer]
		if !ok {
			return ErrBadDirectory
		}
		if candidate.audience != current.audience {
			return ErrBadDirectory
		}
		if current.retracted && !candidate.retracted {
			return ErrBadDirectory
		}
		if candidate.version < current.version {
			return ErrBadDirectory
		}
		if candidate.version == current.version {
			if candidate.hasDocument() != current.hasDocument() {
				return ErrBadDirectory
			}
			if current.hasDocument() && candidate.document(issuer) != current.document(issuer) {
				return ErrBadDirectory
			}
		}
	}
	for leaseID, current := range d.leases {
		candidate, ok := loaded.leases[leaseID]
		if !ok {
			return ErrBadDirectory
		}
		if candidate.lease.Issuer != current.lease.Issuer ||
			candidate.lease.ObservedVersion != current.lease.ObservedVersion ||
			candidate.lease.AcquiredAt != current.lease.AcquiredAt {
			return ErrBadDirectory
		}
		if current.lease.State != LeaseHeld && candidate.lease.State != current.lease.State {
			return ErrBadDirectory
		}
	}

	d.policy = loaded.policy
	d.now = loaded.now
	d.seq = loaded.seq
	d.issuers = loaded.issuers
	d.leases = loaded.leases
	d.active = loaded.active
	d.audiences = loaded.audiences
	d.stats = loaded.stats
	return nil
}

// directoryState is the serialized form written by ExportDirectory.
type directoryState struct {
	Policy  Policy
	Now     int
	Seq     uint64
	Issuers []DirectoryIssuer
	Leases  []RefreshLease
	Stats   DirectoryStats
}

// DirectoryIssuer is one issuer document inside a directory export.
type DirectoryIssuer struct {
	View EntryView
	Doc  Document
}

type loadedDirectory struct {
	policy    Policy
	now       int
	seq       uint64
	issuers   map[string]*issuerEntry
	leases    map[string]*leaseEntry
	active    map[string]string
	audiences map[string]*audienceIndex
	stats     DirectoryStats
}

// encodeDirectoryState encodes a directory state record.
func encodeDirectoryState(state directoryState) ([]byte, error) {
	return json.Marshal(state)
}

func decodeDirectoryState(data []byte) (directoryState, error) {
	var state directoryState
	if len(bytes.TrimSpace(data)) == 0 {
		return state, ErrBadDirectory
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return directoryState{}, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return directoryState{}, ErrBadDirectory
	}
	return state, nil
}

func buildDirectory(state directoryState) (loadedDirectory, error) {
	var loaded loadedDirectory
	if !validPolicy(state.Policy) || state.Now < 0 || !validStats(state.Stats) {
		return loaded, ErrBadDirectory
	}

	loaded.policy = state.Policy
	loaded.now = state.Now
	loaded.seq = state.Seq
	loaded.issuers = make(map[string]*issuerEntry, len(state.Issuers))
	loaded.leases = make(map[string]*leaseEntry, len(state.Leases))
	loaded.active = make(map[string]string)
	loaded.audiences = make(map[string]*audienceIndex)
	loaded.stats = state.Stats

	live := 0
	for _, record := range state.Issuers {
		issuer := record.View.Issuer
		audience := record.View.Audience
		if issuer == "" || audience == "" || record.View.Version < 0 || record.View.PublishedAt < 0 {
			return loadedDirectory{}, ErrBadDirectory
		}
		if _, exists := loaded.issuers[issuer]; exists {
			return loadedDirectory{}, ErrBadDirectory
		}

		entry := &issuerEntry{
			audience:    audience,
			version:     record.View.Version,
			publishedAt: record.View.PublishedAt,
			retracted:   record.View.State == EntryRetracted,
		}
		if entry.hasDocument() {
			if record.Doc.Version != entry.version || record.Doc.Issuer != issuer ||
				record.Doc.Audience != audience || record.Doc.PublishedAt != entry.publishedAt ||
				record.Doc.JWKSURI == "" || record.Doc.AuthEndpoint == "" ||
				entry.publishedAt > loaded.now {
				return loadedDirectory{}, ErrBadDirectory
			}
			entry.jwksURI = record.Doc.JWKSURI
			entry.authEndpoint = record.Doc.AuthEndpoint
		} else {
			if record.Doc != (Document{}) || entry.publishedAt != 0 {
				return loadedDirectory{}, ErrBadDirectory
			}
		}

		switch record.View.State {
		case EntryRetracted:
			// Retraction is retained for audit and does not participate in the live index.
		default:
			if entry.retracted || record.View.State != entry.state(state.Policy, loaded.now) {
				return loadedDirectory{}, ErrBadDirectory
			}
			live++
			addLoadedAudience(&loaded, audience, issuer)
		}

		loaded.issuers[issuer] = entry
	}
	if live > state.Policy.MaxIssuers {
		return loadedDirectory{}, ErrBadDirectory
	}

	held := 0
	for _, lease := range state.Leases {
		if lease.ID == "" || lease.Issuer == "" || lease.ObservedVersion < 0 || lease.AcquiredAt < 0 ||
			lease.AcquiredAt > loaded.now || !validLeaseState(lease.State) {
			return loadedDirectory{}, ErrBadDirectory
		}
		if _, exists := loaded.leases[lease.ID]; exists {
			return loadedDirectory{}, ErrBadDirectory
		}
		entry, ok := loaded.issuers[lease.Issuer]
		if !ok {
			return loadedDirectory{}, ErrBadDirectory
		}
		if lease.State == LeaseHeld {
			if entry.retracted || !entry.hasDocument() || lease.ObservedVersion != entry.version {
				return loadedDirectory{}, ErrBadDirectory
			}
			if _, exists := loaded.active[lease.Issuer]; exists {
				return loadedDirectory{}, ErrBadDirectory
			}
			loaded.active[lease.Issuer] = lease.ID
			held++
		}
		created := lease
		loaded.leases[lease.ID] = &leaseEntry{lease: created}
	}
	if held > state.Policy.MaxRefreshLeases {
		return loadedDirectory{}, ErrBadDirectory
	}

	return loaded, nil
}

func validStats(stats DirectoryStats) bool {
	return stats.Issuers >= 0 && stats.Warm >= 0 && stats.Stale >= 0 && stats.Expired >= 0 &&
		stats.Retracted >= 0 && stats.Refreshes >= 0 && stats.Resolves >= 0 &&
		stats.Rejections >= 0 && stats.Coalesced >= 0 && stats.Abandoned >= 0 &&
		stats.MetadataChecks >= 0
}

func validLeaseState(state string) bool {
	switch state {
	case LeaseHeld, LeaseCommitted, LeaseAbandoned, LeaseSuperseded:
		return true
	default:
		return false
	}
}

func addLoadedAudience(loaded *loadedDirectory, audience, issuer string) {
	indexed := loaded.audiences[audience]
	if indexed == nil {
		indexed = &audienceIndex{}
		loaded.audiences[audience] = indexed
	}
	indexed.issuers = append(indexed.issuers, issuer)
}

func (d *DiscoveryDirectory) addAudienceLocked(audience, issuer string, entry *issuerEntry) {
	indexed := d.audiences[audience]
	if indexed == nil {
		indexed = &audienceIndex{}
		d.audiences[audience] = indexed
	}
	indexed.issuers = append(indexed.issuers, issuer)
}

func (d *DiscoveryDirectory) liveIssuerCountLocked() int {
	count := 0
	for _, entry := range d.issuers {
		if !entry.retracted {
			count++
		}
	}
	return count
}

func (d *DiscoveryDirectory) nextLeaseIDLocked() string {
	for {
		d.seq++
		id := "lease-" + strconv.FormatUint(d.seq, 10)
		if _, exists := d.leases[id]; !exists {
			return id
		}
	}
}

func (d *DiscoveryDirectory) publishLocked(issuer string, entry *issuerEntry, jwksURI, authEndpoint string) Document {
	if _, ok := d.active[issuer]; ok {
		d.supersedeHeldLocked(issuer)
	}

	entry.version++
	entry.publishedAt = d.now
	entry.jwksURI = jwksURI
	entry.authEndpoint = authEndpoint
	return entry.document(issuer)
}

func (d *DiscoveryDirectory) supersedeHeldLocked(issuer string) {
	leaseID, ok := d.active[issuer]
	if !ok {
		return
	}
	if stored, ok := d.leases[leaseID]; ok && stored.lease.State == LeaseHeld {
		stored.lease.State = LeaseSuperseded
	}
	delete(d.active, issuer)
}

func (d *DiscoveryDirectory) classifyLocked(age int) (string, string) {
	if age <= d.policy.FreshTicks {
		return FreshnessFresh, EntryWarm
	}
	if age-d.policy.FreshTicks <= d.policy.StaleGraceTicks {
		return FreshnessStale, EntryStale
	}
	return "", EntryExpired
}

func classifyState(policy Policy, age int) string {
	if age <= policy.FreshTicks {
		return EntryWarm
	}
	if age-policy.FreshTicks <= policy.StaleGraceTicks {
		return EntryStale
	}
	return EntryExpired
}

// validPolicy reports whether the policy is usable.
func validPolicy(policy Policy) bool {
	return policy.FreshTicks > 0 && policy.StaleGraceTicks > 0 &&
		policy.MaxIssuers > 0 && policy.MaxRefreshLeases > 0 &&
		policy.MaxMetadataChecks > 0
}

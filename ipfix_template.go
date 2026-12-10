package task

import (
	"errors"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the IPFIX template registry.
var (
	ErrConfig             = errors.New("invalid template config")
	ErrArgument           = errors.New("invalid template argument")
	ErrUnknownExporter    = errors.New("unknown exporter")
	ErrDuplicateExporter  = errors.New("exporter already admitted")
	ErrExporterLimit      = errors.New("exporter table full")
	ErrTemplateLimit      = errors.New("template table full")
	ErrFieldLimit         = errors.New("field table full")
	ErrUnknownTemplate    = errors.New("unknown template")
	ErrStaleGeneration    = errors.New("stale exporter session")
	ErrFieldCount         = errors.New("field count does not match the template")
	ErrSequenceRegression = errors.New("sequence number went backwards")
	ErrUnknownTicket      = errors.New("unknown restart ticket")
	ErrDuplicateTicket    = errors.New("exporter already has a pending restart")
	ErrTicketClosed       = errors.New("restart ticket already closed")
	ErrSnapshot           = errors.New("malformed template snapshot")
	ErrInvariant          = errors.New("template registry invariant violated")
)

// Config bounds one IPFIX template registry. Every bound must be positive.
type Config struct {
	MaxExporters int // exporters that may be admitted at once
	MaxTemplates int // templates one exporter may hold
	MaxFields    int // fields one template may carry
	MaxScan      int // entries one operation may inspect
}

// ExporterView reports one admitted exporter.
type ExporterView struct {
	Exporter     string
	Session      uint64
	Templates    int
	Records      int64
	LastSequence uint32
	HasSequence  bool
}

// TemplateView reports one registered template.
type TemplateView struct {
	Exporter string
	Template uint32
	Fields   []string
	Revision uint64
	Session  uint64
	Records  int64
}

// WithdrawReport describes one withdrawn template.
type WithdrawReport struct {
	Exporter  string
	Template  uint32
	Removed   bool
	Templates int
	Scanned   int
	Ledger    uint64
}

// DataReceipt is the outcome of one accepted data record.
type DataReceipt struct {
	Exporter string
	Template uint32
	Sequence uint32
	Fields   []string
	Values   []string
	Records  int64
	Cached   bool
	Scanned  int
	Ledger   uint64
}

// RestartTicket is one open exporter-restart ceremony.
type RestartTicket struct {
	Ticket    string
	Exporter  string
	Session   uint64
	Templates int
}

// RestartReport describes one confirmed exporter restart.
type RestartReport struct {
	Exporter  string
	Ticket    string
	Session   uint64
	Withdrawn int
	Templates int
	Scanned   int
	Ledger    uint64
}

// Summary reports the shape of the registry.
type Summary struct {
	Exporters int
	Templates int
	Records   int64
	Cached    int
	Revision  uint64
}

// Stats counts the activity of one registry.
type Stats struct {
	Admitted    int64
	Registered  int64
	Redefined   int64
	Withdrawn   int64
	DataRecords int64
	Restarts    int64
	Tickets     int64
	Aborts      int64
	Rejected    int64
	Restores    int64
	Scanned     int
	Exporters   int
	Templates   int
	Cached      int
	Revision    uint64
}

// templateRow keeps one registered template and its decoded field list.
type templateRow struct {
	template uint32
	fields   []string
	revision uint64
	session  uint64
	records  int64
}

// exporterRow keeps one admitted exporter and its templates.
type exporterRow struct {
	exporter  string
	session   uint64
	templates map[uint32]*templateRow
	records   int64
	dataSeq   uint32
	hasSeq    bool
}

// cachedSpec is one decoded template spec kept for data decoding. It is only
// reusable while the template revision and exporter session still match.
type cachedSpec struct {
	fields   []string
	revision uint64
	session  uint64
}

// templateKey identifies one template of one exporter.
type templateKey struct {
	exporter string
	template uint32
}

// restartRow is one exporter-restart ceremony.
type restartRow struct {
	ticket    string
	exporter  string
	session   uint64
	templates int
	open      bool
}

// IPFIXTemplateRegistry arbitrates the exporter table and the decoded template
// cache. The exporter side keeps admitted exporters, their session, templates,
// records and data-sequence watermark; the decode side keeps one cached spec per
// template. Both sides share one exporter cap, one template cap, one field cap,
// one ledger revision and one set of counters.
type IPFIXTemplateRegistry struct {
	cfg Config

	mu         sync.Mutex
	ledger     uint64
	exporters  map[string]*exporterRow
	cache      map[templateKey]cachedSpec
	tickets    map[string]*restartRow
	pending    map[string]string
	nextTicket uint64
	lastData   DataReceipt
	lastDrop   WithdrawReport
	stats      Stats
}

// NewIPFIXTemplateRegistry builds an empty registry with the given bounds.
func NewIPFIXTemplateRegistry(cfg Config) *IPFIXTemplateRegistry {
	return &IPFIXTemplateRegistry{
		cfg:       cfg,
		exporters: make(map[string]*exporterRow),
		cache:     make(map[templateKey]cachedSpec),
		tickets:   make(map[string]*restartRow),
		pending:   make(map[string]string),
	}
}

// Config returns the bounds the registry was built with.
func (r *IPFIXTemplateRegistry) Config() Config {
	return r.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the exporters, templates or fields the
// registry already holds. A rejected configuration must leave the previous
// bounds and every table untouched.
func (r *IPFIXTemplateRegistry) Configure(cfg Config) error {
	return errNotImplemented
}

// Generation reports the current revision of the whole registry.
func (r *IPFIXTemplateRegistry) Generation() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ledger
}

// ExporterCount reports how many exporters are admitted.
func (r *IPFIXTemplateRegistry) ExporterCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.exporters)
}

// Exporters lists the admitted exporters in ascending identifier order.
func (r *IPFIXTemplateRegistry) Exporters() []ExporterView {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.exporters))
	for id := range r.exporters {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	views := make([]ExporterView, 0, len(ids))
	for _, id := range ids {
		views = append(views, r.exporterView(r.exporters[id]))
	}
	return views
}

// Exporter reports one admitted exporter.
func (r *IPFIXTemplateRegistry) Exporter(exporterID string) (ExporterView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row, ok := r.exporters[exporterID]
	if !ok {
		return ExporterView{}, false
	}
	return r.exporterView(row), true
}

// Template reports one registered template.
func (r *IPFIXTemplateRegistry) Template(exporterID string, templateID uint32) (TemplateView, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	exporter, ok := r.exporters[exporterID]
	if !ok {
		return TemplateView{}, false
	}
	row, ok := exporter.templates[templateID]
	if !ok {
		return TemplateView{}, false
	}
	return r.templateView(exporterID, row), true
}

// Templates lists the templates of one exporter in ascending template order.
func (r *IPFIXTemplateRegistry) Templates(exporterID string) []TemplateView {
	r.mu.Lock()
	defer r.mu.Unlock()
	exporter, ok := r.exporters[exporterID]
	if !ok {
		return nil
	}
	ids := make([]uint32, 0, len(exporter.templates))
	for id := range exporter.templates {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	views := make([]TemplateView, 0, len(ids))
	for _, id := range ids {
		views = append(views, r.templateView(exporterID, exporter.templates[id]))
	}
	return views
}

// TemplateCount reports how many templates one exporter holds.
func (r *IPFIXTemplateRegistry) TemplateCount(exporterID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	exporter, ok := r.exporters[exporterID]
	if !ok {
		return 0
	}
	return len(exporter.templates)
}

// FieldNames lists the decoded field names of one template.
func (r *IPFIXTemplateRegistry) FieldNames(exporterID string, templateID uint32) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	exporter, ok := r.exporters[exporterID]
	if !ok {
		return nil
	}
	row, ok := exporter.templates[templateID]
	if !ok {
		return nil
	}
	return append([]string(nil), row.fields...)
}

// LastSequence reports the data sequence number one exporter last accepted.
func (r *IPFIXTemplateRegistry) LastSequence(exporterID string) (uint32, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	exporter, ok := r.exporters[exporterID]
	if !ok {
		return 0, false
	}
	return exporter.dataSeq, exporter.hasSeq
}

// TemplateCacheCount reports how many decoded template specs are cached.
func (r *IPFIXTemplateRegistry) TemplateCacheCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.cache)
}

// AdmitExporter admits one exporter. The identifier must be non-empty, must be
// unique and the exporter table must still have room. A new exporter starts at
// session zero with no templates and no accepted data sequence.
func (r *IPFIXTemplateRegistry) AdmitExporter(exporterID string) (ExporterView, error) {
	return ExporterView{}, errNotImplemented
}

// RegisterTemplate registers or replaces one template. The expected session
// must equal the exporter session; a stale session is rejected with
// ErrStaleGeneration. The template identifier must be positive, the field list
// must be non-empty, must not repeat a field and must fit the field bound.
// Registering an existing template replaces its field list, advances its
// revision, resets its record count and drops the cached spec. The view's
// Revision is the template revision and Session the exporter session.
func (r *IPFIXTemplateRegistry) RegisterTemplate(exporterID string, templateID uint32, fields []string, expected uint64) (TemplateView, error) {
	return TemplateView{}, errNotImplemented
}

// WithdrawTemplate removes one template. The expected session must equal the
// exporter session. An accepted withdrawal drops the template and its cached
// spec.
func (r *IPFIXTemplateRegistry) WithdrawTemplate(exporterID string, templateID uint32, expected uint64) (WithdrawReport, error) {
	return WithdrawReport{}, errNotImplemented
}

// ReceiveData decodes one data record through one template. The exporter and
// the template must exist, the value count must equal the field count and the
// sequence number must be strictly greater than the last accepted one. A cached
// spec is reused only while its template revision and exporter session are
// still current; otherwise it is rebuilt from the template table.
func (r *IPFIXTemplateRegistry) ReceiveData(exporterID string, templateID uint32, sequence uint32, values []string) (DataReceipt, error) {
	return DataReceipt{}, errNotImplemented
}

// BeginRestart opens one exporter-restart ceremony. The expected session must
// equal the current session, and the ticket records the session and the number
// of templates at the moment it is opened. One exporter may carry at most one
// open ticket. The ticket's Session is the exporter session at open time.
func (r *IPFIXTemplateRegistry) BeginRestart(exporterID string, expected uint64) (RestartTicket, error) {
	return RestartTicket{}, errNotImplemented
}

// ConfirmRestart completes one restart ceremony. The ticket must still be open,
// the exporter must still exist and the session must still equal the session
// captured at open time; a session that moved in between is rejected with
// ErrStaleGeneration. An accepted confirmation withdraws every template of the
// exporter, drops their cached specs, advances the session and starts a fresh
// data sequence. The report's Session is the new exporter session.
func (r *IPFIXTemplateRegistry) ConfirmRestart(ticketID string) (RestartReport, error) {
	return RestartReport{}, errNotImplemented
}

// AbortRestart closes one open restart ticket without touching the exporter.
func (r *IPFIXTemplateRegistry) AbortRestart(ticketID string) error {
	return errNotImplemented
}

// PendingRestart reports the open restart ticket of one exporter.
func (r *IPFIXTemplateRegistry) PendingRestart(exporterID string) (RestartTicket, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ticketID, ok := r.pending[exporterID]
	if !ok {
		return RestartTicket{}, false
	}
	row, ok := r.tickets[ticketID]
	if !ok || !row.open {
		return RestartTicket{}, false
	}
	return RestartTicket{Ticket: row.ticket, Exporter: row.exporter, Session: row.session, Templates: row.templates}, true
}

// Snapshot exports the whole registry as opaque bytes.
func (r *IPFIXTemplateRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry with one exported earlier. Bounds, ledger
// revision, exporters, sessions, templates, decoded specs, sequence watermarks
// and counters are restored together; a malformed payload is rejected without
// changing the current registry.
func (r *IPFIXTemplateRegistry) Restore(data []byte) error {
	return errNotImplemented
}

// Validate checks the internal consistency of the registry.
func (r *IPFIXTemplateRegistry) Validate() error {
	return errNotImplemented
}

// Summary reports the shape of the registry. Cached counts the decoded template
// specs currently held.
func (r *IPFIXTemplateRegistry) Summary() Summary {
	r.mu.Lock()
	defer r.mu.Unlock()
	summary := Summary{Exporters: len(r.exporters), Cached: len(r.cache), Revision: r.ledger}
	for _, exporter := range r.exporters {
		summary.Templates += len(exporter.templates)
		summary.Records += exporter.records
	}
	return summary
}

// Stats reports the counters of the registry.
func (r *IPFIXTemplateRegistry) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	stats := r.stats
	stats.Exporters = len(r.exporters)
	stats.Templates = 0
	for _, exporter := range r.exporters {
		stats.Templates += len(exporter.templates)
	}
	stats.Cached = len(r.cache)
	stats.Revision = r.ledger
	return stats
}

// LastData reports the most recent accepted data record.
func (r *IPFIXTemplateRegistry) LastData() DataReceipt {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastData
}

// LastWithdraw reports the most recent withdrawn template.
func (r *IPFIXTemplateRegistry) LastWithdraw() WithdrawReport {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastDrop
}

func (r *IPFIXTemplateRegistry) exporterView(row *exporterRow) ExporterView {
	return ExporterView{
		Exporter:     row.exporter,
		Session:      row.session,
		Templates:    len(row.templates),
		Records:      row.records,
		LastSequence: row.dataSeq,
		HasSequence:  row.hasSeq,
	}
}

func (r *IPFIXTemplateRegistry) templateView(exporterID string, row *templateRow) TemplateView {
	return TemplateView{
		Exporter: exporterID,
		Template: row.template,
		Fields:   append([]string(nil), row.fields...),
		Revision: row.revision,
		Session:  row.session,
		Records:  row.records,
	}
}

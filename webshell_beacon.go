package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported by the webshell beacon detector.
var (
	ErrConfig             = errors.New("invalid beacon detector config")
	ErrArgument           = errors.New("invalid beacon argument")
	ErrUnknownFile        = errors.New("unknown file")
	ErrDuplicateFile      = errors.New("file already registered")
	ErrFileLimit          = errors.New("file table full")
	ErrFileQuarantined    = errors.New("file is quarantined")
	ErrUnknownSession     = errors.New("unknown session")
	ErrDuplicateSession   = errors.New("session already started")
	ErrSessionClosed      = errors.New("session already closed")
	ErrSessionLimit       = errors.New("session table full")
	ErrCommandLimit       = errors.New("session command budget exhausted")
	ErrAlertLimit         = errors.New("alert table full")
	ErrAlreadyQuarantined = errors.New("file already quarantined")
	ErrNotQuarantined     = errors.New("file is not quarantined")
	ErrNotMalicious       = errors.New("file has no malicious verdict")
	ErrSnapshot           = errors.New("malformed beacon snapshot")
	ErrInvariant          = errors.New("beacon detector invariant violated")
)

// Verdict is the standing judgement of one file or session.
type Verdict string

// Verdicts a file or session may carry.
const (
	VerdictClean      Verdict = "clean"
	VerdictSuspicious Verdict = "suspicious"
	VerdictMalicious  Verdict = "malicious"
)

// Config bounds one webshell beacon detector. Every bound must be positive.
type Config struct {
	MaxFiles       int // files that may be registered
	MaxSessions    int // sessions that may be in flight
	MaxCommands    int // commands retained for one session
	MaxAlerts      int // alerts the detector may hold
	BeaconCommands int // commands that make one session beacon-like
	MaxScan        int // entries one operation may inspect
}

// FileSpec declares one file known to the detector.
type FileSpec struct {
	Path   string
	Digest string
	Size   int64
}

// FileView reports one registered file.
type FileView struct {
	Path        string
	Digest      string
	Verdict     Verdict
	Quarantined bool
	Scans       int
	Sessions    int
	Revision    uint64
}

// ScanReceipt is the outcome of one file scan.
type ScanReceipt struct {
	Path     string
	Digest   string
	Verdict  Verdict
	Commands int
	Scanned  int
	Revision uint64
}

// RequestSample is one request observed against one path.
type RequestSample struct {
	Path    string
	Command string
	Peer    string
}

// RequestVerdict is the outcome of one request judgement.
type RequestVerdict struct {
	Path     string
	Digest   string
	Verdict  Verdict
	Reason   string
	Cached   bool
	Commands int
	Revision uint64
}

// SessionView reports one request session.
type SessionView struct {
	Session  string
	Path     string
	Digest   string
	Commands int
	Verdict  Verdict
	Open     bool
	Revision uint64
}

// CommandReceipt is the outcome of one recorded command.
type CommandReceipt struct {
	Session  string
	Path     string
	Commands int
	Verdict  Verdict
	Scanned  int
	Revision uint64
}

// QuarantineReceipt is the outcome of one quarantine or release.
type QuarantineReceipt struct {
	Path        string
	Quarantined bool
	Sessions    int
	Alerts      int
	Revision    uint64
}

// AlertView reports one retained alert.
type AlertView struct {
	Path     string
	Session  string
	Digest   string
	Verdict  Verdict
	Commands int
}

// SweepReport describes one retention pass over file rows and sessions.
type SweepReport struct {
	Scanned  int
	Retired  int
	Kept     int
	Revision uint64
}

// Summary reports the shape of the detector.
type Summary struct {
	Files       int
	Quarantined int
	Sessions    int
	Alerts      int
	Commands    int
	Revision    uint64
}

// Stats counts the activity of one detector.
type Stats struct {
	Registered    int64
	Replaced      int64
	Scans         int64
	Requests      int64
	SessionStarts int64
	Commands      int64
	Quarantines   int64
	Releases      int64
	Sweeps        int64
	Restores      int64
	Rejected      int64
	Alerts        int64
	Files         int
	Quarantined   int
	Sessions      int
	CommandRows   int
	Scanned       int
	Revision      uint64
}

// fileRow is one file's known digest and standing judgement.
type fileRow struct {
	path           string
	digest         string
	size           int64
	verdict        Verdict
	quarantined    bool
	scans          int
	revision       uint64
	pendingRetired int
	sessionIDs     []string
	maxCommands    int
	openMax        int
	openBeacon     int
	alertKeys      []alertKey
}

// sessionRow is one request session bound to the digest it started under.
type sessionRow struct {
	session  string
	path     string
	digest   string
	commands int
	verdict  Verdict
	open     bool
	revision uint64
}

type alertKey struct {
	path    string
	session string
	digest  string
}

type pathDigest struct {
	path   string
	digest string
}

// WebshellBeaconDetector arbitrates the file fingerprint table and the request
// session ledger. The file side keeps the known digest, the standing verdict
// and the quarantine marker of every path; the request side keeps sessions
// bound to the digest they started under, the command sequence of every
// session, the retained alerts and the retention sweep. Both subsystems share
// one file cap, one session cap, one command budget, one revision and one set
// of counters.
type WebshellBeaconDetector struct {
	cfg Config

	mu             sync.Mutex
	revision       uint64
	files          map[string]*fileRow
	fileOrder      []string
	sessions       map[string]*sessionRow
	alerts         map[alertKey]AlertView
	digestAlerts   map[pathDigest]int
	dirty          map[string]struct{}
	dirtyOrder     []string
	dirtyHead      int
	sweepCursor    int
	commandRows    int
	scannedFiles   int
	quarantined    int
	lastScan       ScanReceipt
	lastRequest    RequestVerdict
	lastQuarantine QuarantineReceipt
	lastSweep      SweepReport
	stats          Stats
}

// NewWebshellBeaconDetector builds a usable, empty detector with the given
// bounds.
func NewWebshellBeaconDetector(cfg Config) *WebshellBeaconDetector {
	return &WebshellBeaconDetector{
		cfg:          cfg,
		files:        make(map[string]*fileRow),
		sessions:     make(map[string]*sessionRow),
		alerts:       make(map[alertKey]AlertView),
		digestAlerts: make(map[pathDigest]int),
		dirty:        make(map[string]struct{}),
	}
}

// Config returns the bounds the detector was built with.
func (d *WebshellBeaconDetector) Config() Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// Configure replaces the bounds used by later operations. Every bound must be
// positive and must not fall below the files, sessions or alerts the detector
// already holds.
func (d *WebshellBeaconDetector) Configure(cfg Config) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(cfg) || cfg.MaxFiles < len(d.files) ||
		cfg.MaxSessions < len(d.sessions) || cfg.MaxAlerts < len(d.alerts) {
		return d.rejectLocked(ErrConfig)
	}
	d.cfg = cfg
	return nil
}

// Generation reports the current revision.
func (d *WebshellBeaconDetector) Generation() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.revision
}

// RegisterFile registers one file path with the digest that is known to be
// benign. The path and the digest must be non-empty, the path must be unique
// and the file table must have room.
func (d *WebshellBeaconDetector) RegisterFile(spec FileSpec) (FileView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return FileView{}, d.rejectLocked(ErrConfig)
	}
	if spec.Path == "" || spec.Digest == "" || spec.Size < 0 {
		return FileView{}, d.rejectLocked(ErrArgument)
	}
	if _, exists := d.files[spec.Path]; exists {
		return FileView{}, d.rejectLocked(ErrDuplicateFile)
	}
	if len(d.files) >= d.cfg.MaxFiles {
		return FileView{}, d.rejectLocked(ErrFileLimit)
	}
	d.revision++
	row := &fileRow{
		path:     spec.Path,
		digest:   spec.Digest,
		size:     spec.Size,
		verdict:  VerdictClean,
		revision: d.revision,
	}
	d.files[spec.Path] = row
	d.fileOrder = append(d.fileOrder, spec.Path)
	d.stats.Registered++
	d.syncStatsLocked()
	return d.fileViewLocked(row), nil
}

// ReplaceFile declares a new known digest for one path, as when an operator
// swaps a compromised script for a clean page. Any judgement retained for the
// path or for the previous digest must stop matching requests.
func (d *WebshellBeaconDetector) ReplaceFile(path, digest string) (FileView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return FileView{}, d.rejectLocked(ErrConfig)
	}
	if path == "" || digest == "" {
		return FileView{}, d.rejectLocked(ErrArgument)
	}
	row, ok := d.files[path]
	if !ok {
		return FileView{}, d.rejectLocked(ErrUnknownFile)
	}

	retired := d.removeSessionsForPathLocked(path) + d.removeAlertsForPathLocked(path)
	if retired > 0 {
		row.pendingRetired += retired
		d.markDirtyLocked(path)
	}

	row.digest = digest
	row.verdict = VerdictClean
	d.revision++
	row.revision = d.revision
	d.stats.Replaced++
	d.syncStatsLocked()
	return d.fileViewLocked(row), nil
}

// File reports one registered file.
func (d *WebshellBeaconDetector) File(path string) (FileView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	row, ok := d.files[path]
	if !ok {
		return FileView{}, false
	}
	return d.fileViewLocked(row), true
}

// Files lists the registered paths in ascending order.
func (d *WebshellBeaconDetector) Files() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.files) == 0 {
		return nil
	}
	out := make([]string, 0, len(d.files))
	for path := range d.files {
		out = append(out, path)
	}
	sort.Strings(out)
	return out
}

// ScanFile judges one observed digest of one path. A digest equal to the known
// digest is clean; any other digest is malicious and raises an alert. The
// judgement is retained against the digest that was scanned.
func (d *WebshellBeaconDetector) ScanFile(path, digest string) (ScanReceipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return ScanReceipt{}, d.rejectLocked(ErrConfig)
	}
	if path == "" || digest == "" {
		return ScanReceipt{}, d.rejectLocked(ErrArgument)
	}
	row, ok := d.files[path]
	if !ok {
		return ScanReceipt{}, d.rejectLocked(ErrUnknownFile)
	}

	verdict := VerdictClean
	if digest != row.digest {
		verdict = VerdictMalicious
		key := alertKey{path: path, digest: digest}
		if _, exists := d.alerts[key]; !exists {
			if len(d.alerts) >= d.cfg.MaxAlerts {
				return ScanReceipt{}, d.rejectLocked(ErrAlertLimit)
			}
			d.addAlertLocked(key, AlertView{
				Path: path, Digest: digest, Verdict: VerdictMalicious,
			})
			d.stats.Alerts++
		}
	}

	if row.scans == 0 {
		d.scannedFiles++
	}
	row.scans++
	row.verdict = verdict
	d.revision++
	row.revision = d.revision
	d.stats.Scans++
	receipt := ScanReceipt{
		Path: path, Digest: digest, Verdict: verdict, Scanned: 1, Revision: d.revision,
	}
	d.lastScan = receipt
	d.lastScan.Scanned = 0
	d.syncStatsLocked()
	return receipt, nil
}

// ScanRequest judges one request against the file table and the request
// sessions. A quarantined path, a retained malicious judgement for the current
// digest, or an open session that reached the beacon command count blocks the
// request. Requests against an unknown path are rejected.
func (d *WebshellBeaconDetector) ScanRequest(sample RequestSample) (RequestVerdict, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return RequestVerdict{}, d.rejectLocked(ErrConfig)
	}
	if sample.Path == "" {
		return RequestVerdict{}, d.rejectLocked(ErrArgument)
	}
	row, ok := d.files[sample.Path]
	if !ok {
		return RequestVerdict{}, d.rejectLocked(ErrUnknownFile)
	}

	d.stats.Requests++
	result := RequestVerdict{
		Path: sample.Path, Digest: row.digest, Verdict: VerdictClean,
		Reason: "clean", Revision: d.revision,
	}
	switch {
	case row.quarantined:
		result.Verdict = VerdictMalicious
		result.Reason = "quarantined"
		result.Cached = true
		result.Commands = row.maxCommands
	case row.verdict == VerdictMalicious:
		result.Verdict = VerdictMalicious
		result.Reason = "retained"
		result.Cached = true
		result.Commands = row.maxCommands
	case row.openBeacon > 0:
		result.Verdict = VerdictMalicious
		result.Reason = "beacon"
		result.Commands = row.openMax
	case d.digestAlerts[pathDigest{path: sample.Path, digest: row.digest}] > 0:
		result.Verdict = VerdictMalicious
		result.Reason = "retained"
		result.Cached = true
		result.Commands = row.maxCommands
	}
	d.lastRequest = result
	return result, nil
}

// QuarantineFile seals one path that carries a malicious judgement. The
// quarantine marker, the retained judgement and the receipt are written
// together; sessions bound to the path are closed.
func (d *WebshellBeaconDetector) QuarantineFile(path string) (QuarantineReceipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return QuarantineReceipt{}, d.rejectLocked(ErrConfig)
	}
	if path == "" {
		return QuarantineReceipt{}, d.rejectLocked(ErrArgument)
	}
	row, ok := d.files[path]
	if !ok {
		return QuarantineReceipt{}, d.rejectLocked(ErrUnknownFile)
	}
	if row.quarantined {
		return QuarantineReceipt{}, d.rejectLocked(ErrAlreadyQuarantined)
	}
	if row.verdict != VerdictMalicious && len(row.alertKeys) == 0 {
		return QuarantineReceipt{}, d.rejectLocked(ErrNotMalicious)
	}

	sessions := len(row.sessionIDs)
	alerts := len(row.alertKeys)
	d.revision++
	for _, id := range row.sessionIDs {
		if session := d.sessions[id]; session != nil {
			session.open = false
			session.revision = d.revision
		}
	}
	row.openMax = 0
	row.openBeacon = 0
	row.quarantined = true
	row.verdict = VerdictMalicious
	row.revision = d.revision
	d.quarantined++
	d.stats.Quarantines++
	receipt := QuarantineReceipt{
		Path: path, Quarantined: true, Sessions: sessions, Alerts: alerts,
		Revision: d.revision,
	}
	d.lastQuarantine = receipt
	d.syncStatsLocked()
	return receipt, nil
}

// ReleaseFile lifts the quarantine marker of one path and drops the alerts and
// sessions retained for it, returning the path to the clean verdict of its
// known digest.
func (d *WebshellBeaconDetector) ReleaseFile(path string) (QuarantineReceipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return QuarantineReceipt{}, d.rejectLocked(ErrConfig)
	}
	if path == "" {
		return QuarantineReceipt{}, d.rejectLocked(ErrArgument)
	}
	row, ok := d.files[path]
	if !ok {
		return QuarantineReceipt{}, d.rejectLocked(ErrUnknownFile)
	}
	if !row.quarantined {
		return QuarantineReceipt{}, d.rejectLocked(ErrNotQuarantined)
	}

	sessions := d.removeSessionsForPathLocked(path)
	alerts := d.removeAlertsForPathLocked(path)
	row.pendingRetired = 0
	delete(d.dirty, path)
	row.quarantined = false
	row.verdict = VerdictClean
	d.revision++
	row.revision = d.revision
	if d.quarantined > 0 {
		d.quarantined--
	}
	d.stats.Releases++
	receipt := QuarantineReceipt{
		Path: path, Quarantined: false, Sessions: sessions, Alerts: alerts,
		Revision: d.revision,
	}
	d.lastQuarantine = receipt
	d.syncStatsLocked()
	return receipt, nil
}

// QuarantinedFiles lists the quarantined paths in ascending order.
func (d *WebshellBeaconDetector) QuarantinedFiles() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.quarantined == 0 {
		return nil
	}
	out := make([]string, 0, d.quarantined)
	for path, row := range d.files {
		if row.quarantined {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

// StartSession opens one request session against one path and binds it to the
// digest the path currently carries. The session identifier must be non-empty
// and unused, the path must exist and must not be quarantined.
func (d *WebshellBeaconDetector) StartSession(session, path string) (SessionView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return SessionView{}, d.rejectLocked(ErrConfig)
	}
	if session == "" || path == "" {
		return SessionView{}, d.rejectLocked(ErrArgument)
	}
	if _, exists := d.sessions[session]; exists {
		return SessionView{}, d.rejectLocked(ErrDuplicateSession)
	}
	row, ok := d.files[path]
	if !ok {
		return SessionView{}, d.rejectLocked(ErrUnknownFile)
	}
	if row.quarantined {
		return SessionView{}, d.rejectLocked(ErrFileQuarantined)
	}
	if len(d.sessions) >= d.cfg.MaxSessions {
		return SessionView{}, d.rejectLocked(ErrSessionLimit)
	}

	d.revision++
	sr := &sessionRow{
		session: session, path: row.path, digest: row.digest, verdict: VerdictClean,
		open: true, revision: d.revision,
	}
	d.sessions[session] = sr
	row.sessionIDs = append(row.sessionIDs, session)
	d.stats.SessionStarts++
	d.syncStatsLocked()
	return d.sessionViewLocked(sr), nil
}

// RecordCommand appends one command to an open session. When the session
// reaches the configured beacon command count it becomes malicious and raises
// an alert; the per-session command budget still applies.
func (d *WebshellBeaconDetector) RecordCommand(session, command string) (CommandReceipt, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return CommandReceipt{}, d.rejectLocked(ErrConfig)
	}
	if command == "" {
		return CommandReceipt{}, d.rejectLocked(ErrArgument)
	}
	sr, ok := d.sessions[session]
	if !ok {
		return CommandReceipt{}, d.rejectLocked(ErrUnknownSession)
	}
	if !sr.open {
		return CommandReceipt{}, d.rejectLocked(ErrSessionClosed)
	}
	if sr.verdict == VerdictMalicious || sr.commands >= d.cfg.MaxCommands {
		return CommandReceipt{}, d.rejectLocked(ErrCommandLimit)
	}

	next := sr.commands + 1
	crosses := next >= d.cfg.BeaconCommands && sr.verdict != VerdictMalicious
	alertKeyValue := alertKey{path: sr.path, session: sr.session, digest: sr.digest}
	if crosses {
		if _, exists := d.alerts[alertKeyValue]; !exists && len(d.alerts) >= d.cfg.MaxAlerts {
			return CommandReceipt{}, d.rejectLocked(ErrAlertLimit)
		}
	}

	oldOpen := sr.open
	oldCommands := sr.commands
	sr.commands = next
	if next >= d.cfg.BeaconCommands {
		sr.verdict = VerdictMalicious
	}
	d.revision++
	sr.revision = d.revision

	row := d.files[sr.path]
	if row.maxCommands < next {
		row.maxCommands = next
	}
	if oldOpen {
		if row.openMax < next {
			row.openMax = next
		}
		if oldCommands < d.cfg.BeaconCommands && next >= d.cfg.BeaconCommands {
			row.openBeacon++
		}
	}

	if crosses {
		d.addAlertLocked(alertKeyValue, AlertView{
			Path: sr.path, Session: sr.session, Digest: sr.digest,
			Verdict: VerdictMalicious, Commands: next,
		})
		d.stats.Alerts++
	} else if sr.verdict == VerdictMalicious {
		if alert, exists := d.alerts[alertKeyValue]; exists {
			alert.Commands = next
			d.alerts[alertKeyValue] = alert
		}
	}

	d.commandRows++
	d.stats.Commands++
	receipt := CommandReceipt{
		Session: sr.session, Path: sr.path, Commands: sr.commands,
		Verdict: sr.verdict, Scanned: 1, Revision: d.revision,
	}
	d.syncStatsLocked()
	return receipt, nil
}

// CloseSession closes one open session. Its command sequence is retained.
func (d *WebshellBeaconDetector) CloseSession(session string) (SessionView, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return SessionView{}, d.rejectLocked(ErrConfig)
	}
	sr, ok := d.sessions[session]
	if !ok {
		return SessionView{}, d.rejectLocked(ErrUnknownSession)
	}
	if !sr.open {
		return SessionView{}, d.rejectLocked(ErrSessionClosed)
	}

	sr.open = false
	d.recomputeOpenLocked(sr.path)
	d.revision++
	sr.revision = d.revision
	return d.sessionViewLocked(sr), nil
}

// Session reports one session.
func (d *WebshellBeaconDetector) Session(session string) (SessionView, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	sr, ok := d.sessions[session]
	if !ok {
		return SessionView{}, false
	}
	return d.sessionViewLocked(sr), true
}

// Sessions lists the known sessions in ascending order.
func (d *WebshellBeaconDetector) Sessions() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.sessions) == 0 {
		return nil
	}
	out := make([]string, 0, len(d.sessions))
	for session := range d.sessions {
		out = append(out, session)
	}
	sort.Strings(out)
	return out
}

// Alerts lists the retained alerts in ascending path order.
func (d *WebshellBeaconDetector) Alerts() []AlertView {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.alerts) == 0 {
		return nil
	}
	out := make([]AlertView, 0, len(d.alerts))
	for _, alert := range d.alerts {
		out = append(out, alert)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].Digest != out[j].Digest {
			return out[i].Digest < out[j].Digest
		}
		return out[i].Session < out[j].Session
	})
	return out
}

// SweepFiles retires the sessions and alerts bound to a digest the path no
// longer carries, and brings the per-path session counts and the summary back
// in step with the retained rows. At most the configured number of files is
// inspected.
func (d *WebshellBeaconDetector) SweepFiles() (SweepReport, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !validConfig(d.cfg) {
		return SweepReport{}, d.rejectLocked(ErrConfig)
	}

	report := SweepReport{Revision: d.revision}
	seen := make(map[string]struct{})
	retiredFiles := make([]*fileRow, 0)

	visit := func(path string) {
		if len(seen) >= d.cfg.MaxScan {
			return
		}
		if _, exists := seen[path]; exists {
			return
		}
		row, ok := d.files[path]
		if !ok {
			return
		}
		seen[path] = struct{}{}
		report.Scanned++
		report.Kept++
		if row.pendingRetired > 0 {
			report.Retired += row.pendingRetired
			row.pendingRetired = 0
			retiredFiles = append(retiredFiles, row)
		}
	}

	// Newly invalidated rows are visited first so a short pass cannot miss the
	// traces the caller just made obsolete.
	for d.dirtyHead < len(d.dirtyOrder) && len(seen) < d.cfg.MaxScan {
		path := d.dirtyOrder[d.dirtyHead]
		d.dirtyHead++
		if _, dirty := d.dirty[path]; !dirty {
			continue
		}
		visit(path)
		delete(d.dirty, path)
	}
	if d.dirtyHead == len(d.dirtyOrder) && len(d.dirty) == 0 {
		d.dirtyOrder = d.dirtyOrder[:0]
		d.dirtyHead = 0
	}

	if len(d.fileOrder) > 0 {
		for i := 0; i < len(d.fileOrder) && len(seen) < d.cfg.MaxScan; i++ {
			path := d.fileOrder[d.sweepCursor%len(d.fileOrder)]
			d.sweepCursor = (d.sweepCursor + 1) % len(d.fileOrder)
			visit(path)
		}
	}

	if report.Retired > 0 {
		d.revision++
		report.Revision = d.revision
		for _, row := range retiredFiles {
			row.revision = d.revision
		}
	}
	d.stats.Sweeps++
	d.lastSweep = report
	d.syncStatsLocked()
	return report, nil
}

// Snapshot exports the detector as opaque bytes.
func (d *WebshellBeaconDetector) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	payload := snapshotPayload{Version: snapshotVersion, Config: d.cfg, Revision: d.revision, Stats: d.stats}
	payload.Files = make([]snapshotFile, 0, len(d.files))
	paths := make([]string, 0, len(d.files))
	for path := range d.files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		row := d.files[path]
		payload.Files = append(payload.Files, snapshotFile{
			Path: row.path, Digest: row.digest, Size: row.size, Verdict: row.verdict,
			Quarantined: row.quarantined, Scans: row.scans, Revision: row.revision,
			PendingRetired: row.pendingRetired,
		})
	}
	sessions := make([]string, 0, len(d.sessions))
	for session := range d.sessions {
		sessions = append(sessions, session)
	}
	sort.Strings(sessions)
	payload.Sessions = make([]snapshotSession, 0, len(sessions))
	for _, session := range sessions {
		sr := d.sessions[session]
		payload.Sessions = append(payload.Sessions, snapshotSession{
			Session: sr.session, Path: sr.path, Digest: sr.digest,
			Commands: sr.commands, Verdict: sr.verdict, Open: sr.open,
			Revision: sr.revision,
		})
	}
	payload.Alerts = d.alertsLocked()
	payload.LastScan = d.lastScan
	payload.LastRequest = d.lastRequest
	payload.LastQuarantine = d.lastQuarantine
	payload.LastSweep = d.lastSweep
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(snapshotPrefix)+len(body))
	out = append(out, snapshotPrefix...)
	out = append(out, body...)
	return out, nil
}

// Restore replaces the whole detector with one exported earlier. The bounds,
// file table, sessions, alerts, revision and counters are restored together; a
// malformed payload is rejected atomically.
func (d *WebshellBeaconDetector) Restore(data []byte) error {
	if !bytes.HasPrefix(data, snapshotPrefix) {
		return ErrSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data[len(snapshotPrefix):], &payload); err != nil || payload.Version != snapshotVersion {
		return ErrSnapshot
	}

	candidate := NewWebshellBeaconDetector(payload.Config)
	candidate.revision = payload.Revision
	candidate.stats = payload.Stats
	candidate.lastScan = payload.LastScan
	candidate.lastRequest = payload.LastRequest
	candidate.lastQuarantine = payload.LastQuarantine
	candidate.lastSweep = payload.LastSweep
	for _, file := range payload.Files {
		if _, exists := candidate.files[file.Path]; exists || file.Path == "" || file.Digest == "" {
			return ErrSnapshot
		}
		row := &fileRow{
			path: file.Path, digest: file.Digest, size: file.Size,
			verdict: file.Verdict, quarantined: file.Quarantined, scans: file.Scans,
			revision: file.Revision, pendingRetired: file.PendingRetired,
		}
		candidate.files[file.Path] = row
		candidate.fileOrder = append(candidate.fileOrder, file.Path)
	}
	sort.Strings(candidate.fileOrder)
	for _, session := range payload.Sessions {
		if session.Session == "" {
			return ErrSnapshot
		}
		if _, exists := candidate.sessions[session.Session]; exists {
			return ErrSnapshot
		}
		candidate.sessions[session.Session] = &sessionRow{
			session: session.Session, path: session.Path, digest: session.Digest,
			commands: session.Commands, verdict: session.Verdict, open: session.Open,
			revision: session.Revision,
		}
	}
	for _, alert := range payload.Alerts {
		key := alertKey{path: alert.Path, session: alert.Session, digest: alert.Digest}
		if _, exists := candidate.alerts[key]; exists {
			return ErrSnapshot
		}
		candidate.alerts[key] = alert
	}
	candidate.rebuildIndexesLocked()

	if err := candidate.validateLocked(); err != nil {
		return ErrSnapshot
	}
	candidate.stats.Restores++
	candidate.syncStatsLocked()

	d.mu.Lock()
	defer d.mu.Unlock()
	d.cfg = candidate.cfg
	d.revision = candidate.revision
	d.files = candidate.files
	d.fileOrder = candidate.fileOrder
	d.sessions = candidate.sessions
	d.alerts = candidate.alerts
	d.digestAlerts = candidate.digestAlerts
	d.dirty = candidate.dirty
	d.dirtyOrder = candidate.dirtyOrder
	d.dirtyHead = 0
	d.sweepCursor = 0
	d.commandRows = candidate.commandRows
	d.scannedFiles = candidate.scannedFiles
	d.quarantined = candidate.quarantined
	d.lastScan = candidate.lastScan
	d.lastRequest = candidate.lastRequest
	d.lastQuarantine = candidate.lastQuarantine
	d.lastSweep = candidate.lastSweep
	d.stats = candidate.stats
	return nil
}

// Validate checks the internal consistency of the detector.
func (d *WebshellBeaconDetector) Validate() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.validateLocked()
}

// Summary reports the shape of the detector.
func (d *WebshellBeaconDetector) Summary() Summary {
	d.mu.Lock()
	defer d.mu.Unlock()
	return Summary{
		Files: len(d.files), Quarantined: d.quarantined, Sessions: len(d.sessions),
		Alerts: len(d.alerts), Commands: d.commandRows, Revision: d.revision,
	}
}

// Stats reports the counters of the detector.
func (d *WebshellBeaconDetector) Stats() Stats {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.syncStatsLocked()
	return d.stats
}

// LastScan reports the most recent accepted file scan.
func (d *WebshellBeaconDetector) LastScan() ScanReceipt {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastScan
}

// LastRequest reports the most recent request judgement.
func (d *WebshellBeaconDetector) LastRequest() RequestVerdict {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastRequest
}

// LastQuarantine reports the most recent quarantine or release.
func (d *WebshellBeaconDetector) LastQuarantine() QuarantineReceipt {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastQuarantine
}

// LastSweep reports the most recent retention pass.
func (d *WebshellBeaconDetector) LastSweep() SweepReport {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastSweep
}

func validConfig(cfg Config) bool {
	return cfg.MaxFiles > 0 && cfg.MaxSessions > 0 && cfg.MaxCommands > 0 &&
		cfg.MaxAlerts > 0 && cfg.BeaconCommands > 0 && cfg.MaxScan > 0
}

func (d *WebshellBeaconDetector) rejectLocked(err error) error {
	d.stats.Rejected++
	return err
}

func (d *WebshellBeaconDetector) syncStatsLocked() {
	d.stats.Files = len(d.files)
	d.stats.Quarantined = d.quarantined
	d.stats.Sessions = len(d.sessions)
	d.stats.CommandRows = d.commandRows
	d.stats.Scanned = d.scannedFiles
	d.stats.Revision = d.revision
}

func (d *WebshellBeaconDetector) fileViewLocked(row *fileRow) FileView {
	return FileView{
		Path: row.path, Digest: row.digest, Verdict: row.verdict,
		Quarantined: row.quarantined, Scans: row.scans,
		Sessions: len(row.sessionIDs), Revision: row.revision,
	}
}

func (d *WebshellBeaconDetector) sessionViewLocked(row *sessionRow) SessionView {
	return SessionView{
		Session: row.session, Path: row.path, Digest: row.digest,
		Commands: row.commands, Verdict: row.verdict, Open: row.open,
		Revision: row.revision,
	}
}

func (d *WebshellBeaconDetector) addAlertLocked(key alertKey, alert AlertView) {
	d.alerts[key] = alert
	if row := d.files[key.path]; row != nil {
		row.alertKeys = append(row.alertKeys, key)
	}
	d.digestAlerts[pathDigest{path: key.path, digest: key.digest}]++
}

func (d *WebshellBeaconDetector) alertsLocked() []AlertView {
	if len(d.alerts) == 0 {
		return nil
	}
	out := make([]AlertView, 0, len(d.alerts))
	for _, alert := range d.alerts {
		out = append(out, alert)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].Digest != out[j].Digest {
			return out[i].Digest < out[j].Digest
		}
		return out[i].Session < out[j].Session
	})
	return out
}

func (d *WebshellBeaconDetector) removeSessionsForPathLocked(path string) int {
	row := d.files[path]
	if row == nil {
		return 0
	}
	count := 0
	for _, session := range row.sessionIDs {
		if sessionRow, ok := d.sessions[session]; ok {
			d.commandRows -= sessionRow.commands
			delete(d.sessions, session)
			count++
		}
	}
	row.sessionIDs = nil
	row.maxCommands = 0
	row.openMax = 0
	row.openBeacon = 0
	return count
}

func (d *WebshellBeaconDetector) removeAlertsForPathLocked(path string) int {
	row := d.files[path]
	if row == nil {
		return 0
	}
	count := 0
	for _, key := range row.alertKeys {
		if _, ok := d.alerts[key]; !ok {
			continue
		}
		delete(d.alerts, key)
		digestKey := pathDigest{path: key.path, digest: key.digest}
		if d.digestAlerts[digestKey] <= 1 {
			delete(d.digestAlerts, digestKey)
		} else {
			d.digestAlerts[digestKey]--
		}
		count++
	}
	row.alertKeys = nil
	return count
}

func (d *WebshellBeaconDetector) recomputeOpenLocked(path string) {
	row := d.files[path]
	if row == nil {
		return
	}
	maxCommands := 0
	beacon := 0
	for _, session := range row.sessionIDs {
		sessionRow := d.sessions[session]
		if sessionRow == nil || !sessionRow.open {
			continue
		}
		if sessionRow.commands > maxCommands {
			maxCommands = sessionRow.commands
		}
		if sessionRow.verdict == VerdictMalicious {
			beacon++
		}
	}
	row.openMax = maxCommands
	row.openBeacon = beacon
}

func (d *WebshellBeaconDetector) markDirtyLocked(path string) {
	if _, exists := d.dirty[path]; !exists {
		d.dirty[path] = struct{}{}
		d.dirtyOrder = append(d.dirtyOrder, path)
	}
}

func (d *WebshellBeaconDetector) rebuildIndexesLocked() {
	d.digestAlerts = make(map[pathDigest]int)
	d.commandRows = 0
	d.scannedFiles = 0
	d.quarantined = 0
	d.dirty = make(map[string]struct{})
	d.dirtyOrder = nil
	d.dirtyHead = 0

	for path, row := range d.files {
		row.sessionIDs = nil
		row.maxCommands = 0
		row.openMax = 0
		row.openBeacon = 0
		row.alertKeys = nil
		if row.scans > 0 {
			d.scannedFiles++
		}
		if row.quarantined {
			d.quarantined++
		}
		if row.pendingRetired > 0 {
			d.dirty[path] = struct{}{}
			d.dirtyOrder = append(d.dirtyOrder, path)
		}
	}
	for session, row := range d.sessions {
		file := d.files[row.path]
		if file == nil {
			continue
		}
		file.sessionIDs = append(file.sessionIDs, session)
		d.commandRows += row.commands
		if row.commands > file.maxCommands {
			file.maxCommands = row.commands
		}
		if row.open {
			if row.commands > file.openMax {
				file.openMax = row.commands
			}
			if row.verdict == VerdictMalicious {
				file.openBeacon++
			}
		}
	}
	for key := range d.alerts {
		d.addAlertLocked(key, d.alerts[key])
	}
	d.syncStatsLocked()
}

func (d *WebshellBeaconDetector) validateLocked() error {
	if !validConfig(d.cfg) || d.files == nil || d.sessions == nil ||
		d.alerts == nil || d.digestAlerts == nil || d.dirty == nil {
		return ErrInvariant
	}
	if d.stats.Files != len(d.files) || d.stats.Sessions != len(d.sessions) ||
		d.stats.CommandRows != d.commandRows || d.stats.Quarantined != d.quarantined ||
		d.stats.Scanned != d.scannedFiles || d.stats.Revision != d.revision ||
		len(d.files) > d.cfg.MaxFiles || len(d.sessions) > d.cfg.MaxSessions ||
		len(d.alerts) > d.cfg.MaxAlerts {
		return ErrInvariant
	}

	scannedFiles := 0
	quarantined := 0
	for path, row := range d.files {
		if row == nil || path != row.path || row.digest == "" || row.size < 0 ||
			row.scans < 0 || row.pendingRetired < 0 || !validVerdict(row.verdict) ||
			row.revision > d.revision {
			return ErrInvariant
		}
		if row.scans > 0 {
			scannedFiles++
		}
		if row.quarantined {
			quarantined++
		}
	}
	if scannedFiles != d.scannedFiles || quarantined != d.quarantined {
		return ErrInvariant
	}

	commandRows := 0
	for session, row := range d.sessions {
		if row == nil || session != row.session || row.path == "" || row.digest == "" ||
			row.commands < 0 || row.revision > d.revision || !validVerdict(row.verdict) {
			return ErrInvariant
		}
		file, ok := d.files[row.path]
		if !ok || file.digest != row.digest {
			return ErrInvariant
		}
		found := false
		for _, id := range file.sessionIDs {
			if id == session {
				found = true
				break
			}
		}
		if !found {
			return ErrInvariant
		}
		commandRows += row.commands
	}
	if commandRows != d.commandRows {
		return ErrInvariant
	}
	for path, file := range d.files {
		seen := make(map[string]struct{}, len(file.sessionIDs))
		for _, session := range file.sessionIDs {
			row, ok := d.sessions[session]
			if !ok || row.path != path {
				return ErrInvariant
			}
			if _, duplicate := seen[session]; duplicate {
				return ErrInvariant
			}
			seen[session] = struct{}{}
		}
	}

	expectedDigestAlerts := make(map[pathDigest]int)
	for key, alert := range d.alerts {
		if key.path != alert.Path || key.session != alert.Session || key.digest != alert.Digest ||
			alert.Path == "" || alert.Digest == "" || alert.Verdict != VerdictMalicious {
			return ErrInvariant
		}
		if _, ok := d.files[alert.Path]; !ok {
			return ErrInvariant
		}
		found := false
		for _, pathKey := range d.files[alert.Path].alertKeys {
			if pathKey == key {
				found = true
				break
			}
		}
		if !found {
			return ErrInvariant
		}
		if alert.Session != "" {
			session, ok := d.sessions[alert.Session]
			if !ok || session.path != alert.Path || session.digest != alert.Digest ||
				session.commands != alert.Commands {
				return ErrInvariant
			}
		} else if alert.Commands != 0 {
			return ErrInvariant
		}
		expectedDigestAlerts[pathDigest{path: alert.Path, digest: alert.Digest}]++
	}
	for _, file := range d.files {
		seen := make(map[alertKey]struct{}, len(file.alertKeys))
		for _, key := range file.alertKeys {
			if _, ok := d.alerts[key]; !ok {
				return ErrInvariant
			}
			if _, duplicate := seen[key]; duplicate {
				return ErrInvariant
			}
			seen[key] = struct{}{}
		}
	}
	if len(expectedDigestAlerts) != len(d.digestAlerts) {
		return ErrInvariant
	}
	for key, count := range expectedDigestAlerts {
		if d.digestAlerts[key] != count {
			return ErrInvariant
		}
	}

	expectedMax := make(map[string]int)
	expectedOpenMax := make(map[string]int)
	expectedOpenBeacon := make(map[string]int)
	for _, row := range d.sessions {
		if row.commands > expectedMax[row.path] {
			expectedMax[row.path] = row.commands
		}
		if row.open {
			if row.commands > expectedOpenMax[row.path] {
				expectedOpenMax[row.path] = row.commands
			}
			if row.verdict == VerdictMalicious {
				expectedOpenBeacon[row.path]++
			}
		}
	}
	for path, value := range expectedMax {
		if d.files[path].maxCommands != value {
			return ErrInvariant
		}
	}
	for path, value := range expectedOpenMax {
		if d.files[path].openMax != value {
			return ErrInvariant
		}
	}
	for path, value := range expectedOpenBeacon {
		if d.files[path].openBeacon != value {
			return ErrInvariant
		}
	}

	if len(d.fileOrder) != len(d.files) {
		return ErrInvariant
	}
	seenFiles := make(map[string]struct{}, len(d.fileOrder))
	for _, path := range d.fileOrder {
		if _, ok := d.files[path]; !ok {
			return ErrInvariant
		}
		if _, duplicate := seenFiles[path]; duplicate {
			return ErrInvariant
		}
		seenFiles[path] = struct{}{}
	}
	for path := range d.dirty {
		if _, ok := d.files[path]; !ok {
			return ErrInvariant
		}
	}
	return nil
}

func validVerdict(verdict Verdict) bool {
	return verdict == VerdictClean || verdict == VerdictSuspicious || verdict == VerdictMalicious
}

const snapshotVersion = 1

var snapshotPrefix = []byte("WSB1\n")

type snapshotPayload struct {
	Version        int               `json:"version"`
	Config         Config            `json:"config"`
	Revision       uint64            `json:"revision"`
	Files          []snapshotFile    `json:"files"`
	Sessions       []snapshotSession `json:"sessions"`
	Alerts         []AlertView       `json:"alerts"`
	Stats          Stats             `json:"stats"`
	LastScan       ScanReceipt       `json:"last_scan"`
	LastRequest    RequestVerdict    `json:"last_request"`
	LastQuarantine QuarantineReceipt `json:"last_quarantine"`
	LastSweep      SweepReport       `json:"last_sweep"`
}

type snapshotFile struct {
	Path           string  `json:"path"`
	Digest         string  `json:"digest"`
	Size           int64   `json:"size"`
	Verdict        Verdict `json:"verdict"`
	Quarantined    bool    `json:"quarantined"`
	Scans          int     `json:"scans"`
	Revision       uint64  `json:"revision"`
	PendingRetired int     `json:"pending_retired"`
}

type snapshotSession struct {
	Session  string  `json:"session"`
	Path     string  `json:"path"`
	Digest   string  `json:"digest"`
	Commands int     `json:"commands"`
	Verdict  Verdict `json:"verdict"`
	Open     bool    `json:"open"`
	Revision uint64  `json:"revision"`
}

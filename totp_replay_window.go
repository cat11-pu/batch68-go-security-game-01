package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Errors reported while registering users, verifying codes, advancing the
// window, pruning used steps and restoring a snapshot.
var (
	ErrInvalidUser      = errors.New("totp replay window: invalid user identifier")
	ErrInvalidCode      = errors.New("totp replay window: invalid code")
	ErrUserUnknown      = errors.New("totp replay window: user unknown")
	ErrUserExists       = errors.New("totp replay window: user already registered")
	ErrUserBudget       = errors.New("totp replay window: user ceiling reached")
	ErrStepReplayed     = errors.New("totp replay window: step already used")
	ErrStepOutOfWindow  = errors.New("totp replay window: step outside window")
	ErrBudgetBelowUsage = errors.New("totp replay window: ceiling below current usage")
	ErrBadConfig        = errors.New("totp replay window: invalid configuration")
	ErrBadSnapshot      = errors.New("totp replay window: malformed snapshot")
	ErrInconsistent     = errors.New("totp replay window: internal accounting inconsistent")
)

// Code shape and hard bounds of one replay window.
const (
	// CodeDigits is the exact number of decimal digits in a code.
	CodeDigits = 6

	MinStepSeconds     = 1
	MaxStepSeconds     = 300
	DefaultStepSeconds = 30

	DefaultWindowSteps = 1
	MaxWindowSteps     = 10

	DefaultMaxUsers = 100000
	MaxUsers        = 1000000

	DefaultStepsPerUser = 32
	MaxStepsPerUser     = 4096

	DefaultSweepBatch = 4096
	MaxSweepBatch     = 65536

	MaxUserIDBytes = 64
	MaxBatchCodes  = 64
)

// Config bounds one replay window. StepSeconds is the width of one time step
// in logical seconds. WindowSteps is how many steps on either side of the
// newest accepted step stay acceptable. MaxUsers is the ceiling on registered
// users. MaxStepsPerUser is the number of used steps retained per user; the
// oldest used step is pruned when a newer one would exceed the cap.
// SweepBatch bounds how many terminal step shells one Sweep frees. A zero or
// negative value is replaced by the documented default by the constructor; the
// constructor clips a value above its hard bound, while Configure rejects such
// a value.
type Config struct {
	StepSeconds     int64
	WindowSteps     int
	MaxUsers        int
	MaxStepsPerUser int
	SweepBatch      int
}

// StepState is the visible condition of one step for one user.
type StepState uint8

// Visible step conditions.
const (
	StepFresh StepState = iota + 1
	StepUsed
	StepOutside
)

// String returns the lower-case name of the state.
func (s StepState) String() string {
	switch s {
	case StepFresh:
		return "fresh"
	case StepUsed:
		return "used"
	case StepOutside:
		return "outside"
	default:
		return "unknown"
	}
}

// VerifyResult is one accepted code. Step is the time step the code belongs to,
// Drift is Step minus the newest accepted step before this call (zero for the
// first acceptance), Sequence is the window-wide acceptance order starting at
// one and WindowStart/WindowEnd bound the acceptable steps afterwards.
type VerifyResult struct {
	User        string
	Step        int64
	Drift       int
	Sequence    uint64
	AcceptedAt  int64
	WindowStart int64
	WindowEnd   int64
}

// StepRecord is one retained used step. Retained steps are kept newest first.
type StepRecord struct {
	User       string
	Step       int64
	Drift      int
	Sequence   uint64
	AcceptedAt int64
}

// CodeView is the non-consuming answer for one code. State reports whether the
// step is fresh, already used or outside the current window.
type CodeView struct {
	User        string
	Step        int64
	Drift       int
	State       StepState
	WindowStart int64
	WindowEnd   int64
}

// UserStamp aggregates the retained steps of one user.
type UserStamp struct {
	User     string
	Accepted int
	Replayed int
	Outside  int
	Steps    int
	LastStep int64
	LastAt   int64
}

// WindowView is the current acceptable step range of one user.
type WindowView struct {
	User        string
	LastStep    int64
	StartStep   int64
	EndStep     int64
	StepSeconds int64
}

// SweepResult summarizes one Sweep. Freed counts the terminal step shells
// released by this call, Remaining counts the terminal shells left for a later
// call and Users is the number of registered users afterwards.
type SweepResult struct {
	Freed     int
	Remaining int
	Users     int
}

// Stats is a point-in-time counter and gauge view of one window. Invalid counts
// structural rejections: an empty or over-long user identifier and a code that
// is not exactly CodeDigits decimal digits. Peeked counts the lookups performed
// by valid Peek calls.
type Stats struct {
	Registered uint64
	Dropped    uint64
	Accepted   uint64
	Replayed   uint64
	Outside    uint64
	Pruned     uint64
	Swept      uint64
	Invalid    uint64
	Peeked     uint64
	Restores   uint64
	Users      int
	Steps      int
	Capacity   int
	Sequence   uint64
}

// stepEntry is the retained shell of one used step. Pruned marks a shell that
// no longer blocks replay but stays retained until Sweep frees it.
type stepEntry struct {
	record StepRecord
	pruned bool
	owner  *userEntry
}

// userEntry groups the retained steps of one user, the pruned shells and the
// newest accepted step that anchors the window.
type userEntry struct {
	stamp    UserStamp
	lastStep int64
	lastSeq  uint64
	steps    map[int64]*stepEntry
	order    []*stepEntry
}

// ReplayWindow owns one user index and the used-step ledger over that index.
// Every accepted step is recorded in the ledger of its user and the window of
// that user is anchored at the newest accepted step. The user index and the
// ledger share one user ceiling, one per-user retention cap and one acceptance
// sequence.
type ReplayWindow struct {
	mu         sync.Mutex
	cfg        Config
	sequence   uint64
	users      map[string]*userEntry
	sweepQueue []*stepEntry
	stats      Stats
}

// NewReplayWindow returns a ready window. A zero or out-of-range configuration
// is clipped to the documented defaults and hard bounds; the returned object is
// never nil.
func NewReplayWindow(cfg Config) *ReplayWindow {
	cfg = normalizeWindowConfig(cfg)
	return &ReplayWindow{
		cfg:   cfg,
		users: make(map[string]*userEntry),
	}
}

// Config returns the effective configuration of the window.
func (w *ReplayWindow) Config() Config {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// validUserID reports whether user is a well-formed identifier: non-empty, at
// most MaxUserIDBytes bytes and drawn from letters, digits and ._- so that
// whitespace and path separators can never smuggle a second identity.
func validUserID(user string) bool {
	if len(user) == 0 || len(user) > MaxUserIDBytes {
		return false
	}
	for i := 0; i < len(user); i++ {
		c := user[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

// validCode reports whether code is exactly CodeDigits decimal digits.
func validCode(code string) bool {
	if len(code) != CodeDigits {
		return false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return false
		}
	}
	return true
}

// windowBounds returns the closed acceptable step range around anchor.
func windowBounds(anchor int64, windowSteps int) (int64, int64) {
	return anchor - int64(windowSteps), anchor + int64(windowSteps)
}

// Configure validates cfg and replaces the bounds used by subsequent
// operations. Unlike the constructor it rejects a value outside the hard
// bounds with ErrBadConfig. A user ceiling below the current user count is
// rejected with ErrBudgetBelowUsage. Registered users, retained steps, the
// sequence and the counters are kept on success.
func (w *ReplayWindow) Configure(cfg Config) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := validateWindowConfig(cfg); err != nil {
		return err
	}
	if cfg.MaxUsers < len(w.users) {
		return ErrBudgetBelowUsage
	}
	w.cfg = cfg
	return nil
}

// RegisterUser validates a user identifier and creates its index entry with the
// window anchored at the step of at. A duplicate user is rejected with
// ErrUserExists; a new user when MaxUsers entries already exist is rejected
// with ErrUserBudget.
func (w *ReplayWindow) RegisterUser(user string, at int64) (UserStamp, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.registerUserLocked(user, at)
}

// registerUserLocked creates the index entry; the caller holds w.mu.
func (w *ReplayWindow) registerUserLocked(user string, at int64) (UserStamp, error) {
	if !validUserID(user) {
		w.stats.Invalid++
		return UserStamp{}, ErrInvalidUser
	}
	if _, exists := w.users[user]; exists {
		return UserStamp{}, ErrUserExists
	}
	if len(w.users) >= w.cfg.MaxUsers {
		return UserStamp{}, ErrUserBudget
	}
	anchor := at / w.cfg.StepSeconds
	entry := &userEntry{
		stamp:    UserStamp{User: user},
		lastStep: anchor,
		steps:    make(map[int64]*stepEntry),
	}
	w.users[user] = entry
	w.stats.Registered++
	return entry.stamp, nil
}

// RegisterBatch validates every user identifier before registering anything and
// then registers the users in order. A batch below one or above MaxBatchCodes
// is rejected with ErrInvalidUser.
func (w *ReplayWindow) RegisterBatch(users []string, at int64) ([]UserStamp, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(users) < 1 || len(users) > MaxBatchCodes {
		w.stats.Invalid++
		return nil, ErrInvalidUser
	}
	for _, user := range users {
		if !validUserID(user) {
			w.stats.Invalid++
			return nil, ErrInvalidUser
		}
	}
	stamps := make([]UserStamp, 0, len(users))
	for _, user := range users {
		stamp, err := w.registerUserLocked(user, at)
		if err != nil {
			return stamps, err
		}
		stamps = append(stamps, stamp)
	}
	return stamps, nil
}

// DropUser removes one user, its retained step shells and its pruned shells and
// reports how many shells were freed. An unknown user is rejected with
// ErrUserUnknown.
func (w *ReplayWindow) DropUser(user string) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	entry, ok := w.users[user]
	if !ok {
		return 0, ErrUserUnknown
	}
	freed := len(entry.order)
	w.stats.Steps -= freed
	for _, shell := range entry.order {
		shell.owner = nil
	}
	w.compactSweepQueueLocked()
	delete(w.users, user)
	w.stats.Dropped++
	return freed, nil
}

// Verify validates one code for one user at the logical instant at. The code is
// exactly CodeDigits decimal digits. The step is at divided by StepSeconds; it
// must fall inside the current window. A step already accepted is rejected with
// ErrStepReplayed; a step outside the window with ErrStepOutOfWindow; an
// unknown user with ErrUserUnknown. A fresh step is accepted exactly once:
// recorded in the ledger, appended to the retention order, used to move the
// window forward when it is newer and returned with its sequence and drift.
func (w *ReplayWindow) Verify(user, code string, at int64) (VerifyResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validUserID(user) {
		w.stats.Invalid++
		return VerifyResult{}, ErrInvalidUser
	}
	if !validCode(code) {
		w.stats.Invalid++
		return VerifyResult{}, ErrInvalidCode
	}
	userEntry, ok := w.users[user]
	if !ok {
		return VerifyResult{}, ErrUserUnknown
	}

	step := at / w.cfg.StepSeconds
	start, end := windowBounds(userEntry.lastStep, w.cfg.WindowSteps)
	if step < start || step > end {
		w.stats.Outside++
		userEntry.stamp.Outside++
		return VerifyResult{
			User:        user,
			Step:        step,
			WindowStart: start,
			WindowEnd:   end,
		}, ErrStepOutOfWindow
	}
	// The single step-record lookup for this decision: one map probe.
	if _, used := userEntry.steps[step]; used {
		w.stats.Replayed++
		userEntry.stamp.Replayed++
		return VerifyResult{
			User:        user,
			Step:        step,
			Drift:       int(step - userEntry.lastStep),
			WindowStart: start,
			WindowEnd:   end,
		}, ErrStepReplayed
	}

	record := w.appendAcceptedLocked(userEntry, user, step, at)
	postStart, postEnd := windowBounds(userEntry.lastStep, w.cfg.WindowSteps)
	return VerifyResult{
		User:        user,
		Step:        step,
		Drift:       record.Drift,
		Sequence:    record.Sequence,
		AcceptedAt:  record.AcceptedAt,
		WindowStart: postStart,
		WindowEnd:   postEnd,
	}, nil
}

// Peek validates one code and reports whether it would be accepted, without
// consuming the step. It reports fresh, used or outside and never changes the
// acceptance counters. An unknown user is rejected with ErrUserUnknown.
func (w *ReplayWindow) Peek(user, code string, at int64) (CodeView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validUserID(user) {
		w.stats.Invalid++
		return CodeView{}, ErrInvalidUser
	}
	if !validCode(code) {
		w.stats.Invalid++
		return CodeView{}, ErrInvalidCode
	}
	userEntry, ok := w.users[user]
	if !ok {
		return CodeView{}, ErrUserUnknown
	}

	step := at / w.cfg.StepSeconds
	start, end := windowBounds(userEntry.lastStep, w.cfg.WindowSteps)
	view := CodeView{
		User:        user,
		Step:        step,
		Drift:       int(step - userEntry.lastStep),
		WindowStart: start,
		WindowEnd:   end,
	}
	switch {
	case step < start || step > end:
		view.State = StepOutside
	case w.stepUsedLocked(userEntry, step):
		view.State = StepUsed
	default:
		view.State = StepFresh
	}
	w.stats.Peeked++
	return view, nil
}

// stepUsedLocked is the one step-record lookup used by Peek.
func (w *ReplayWindow) stepUsedLocked(userEntry *userEntry, step int64) bool {
	_, ok := userEntry.steps[step]
	return ok
}

// MarkStep records one used step explicitly, for imported history, and returns
// its record. It applies the same window and replay rules as Verify: a duplicate
// step is rejected with ErrStepReplayed and a step outside the window with
// ErrStepOutOfWindow. The step must be positive.
func (w *ReplayWindow) MarkStep(user string, step, at int64) (StepRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !validUserID(user) {
		w.stats.Invalid++
		return StepRecord{}, ErrInvalidUser
	}
	if step <= 0 {
		w.stats.Outside++
		return StepRecord{}, ErrStepOutOfWindow
	}
	userEntry, ok := w.users[user]
	if !ok {
		return StepRecord{}, ErrUserUnknown
	}

	start, end := windowBounds(userEntry.lastStep, w.cfg.WindowSteps)
	if step < start || step > end {
		w.stats.Outside++
		userEntry.stamp.Outside++
		return StepRecord{}, ErrStepOutOfWindow
	}
	if _, used := userEntry.steps[step]; used {
		w.stats.Replayed++
		userEntry.stamp.Replayed++
		return StepRecord{}, ErrStepReplayed
	}
	return w.appendAcceptedLocked(userEntry, user, step, at), nil
}

// appendAcceptedLocked commits one fresh step. The caller holds w.mu and has
// already performed the window and replay checks with the single step lookup.
// The check and the insertion happen under the same lock, so concurrent
// submissions of the same step have exactly one winner.
func (w *ReplayWindow) appendAcceptedLocked(userEntry *userEntry, user string, step, at int64) StepRecord {
	// Make room under the per-user retention cap before inserting so the
	// acceptance order never grows past the cap by a transient element.
	for len(userEntry.steps) >= w.cfg.MaxStepsPerUser {
		if !w.evictOldestActiveLocked(userEntry) {
			break
		}
	}

	w.sequence++
	sequence := w.sequence
	drift := int(step - userEntry.lastStep)
	record := StepRecord{
		User:       user,
		Step:       step,
		Drift:      drift,
		Sequence:   sequence,
		AcceptedAt: at,
	}
	shell := &stepEntry{record: record, owner: userEntry}
	userEntry.steps[step] = shell
	userEntry.order = append(userEntry.order, shell)
	userEntry.lastSeq = sequence

	userEntry.stamp.Accepted++
	userEntry.stamp.Steps = len(userEntry.steps)
	userEntry.stamp.LastAt = at
	if step > userEntry.lastStep {
		userEntry.lastStep = step
	}
	userEntry.stamp.LastStep = userEntry.lastStep

	w.stats.Accepted++
	w.stats.Steps++
	return record
}

// evictOldestActiveLocked removes the oldest active shell in acceptance order
// completely and reports whether one was evicted. The cumulative Pruned
// counter records the eviction.
func (w *ReplayWindow) evictOldestActiveLocked(userEntry *userEntry) bool {
	index := -1
	for i, shell := range userEntry.order {
		if !shell.pruned {
			index = i
			break
		}
	}
	if index < 0 {
		return false
	}
	shell := userEntry.order[index]
	delete(userEntry.steps, shell.record.Step)
	userEntry.order = append(userEntry.order[:index], userEntry.order[index+1:]...)
	shell.owner = nil
	w.stats.Steps--
	w.stats.Pruned++
	userEntry.stamp.Steps = len(userEntry.steps)
	return true
}

// Advance moves one user's newest accepted step to step, dropping retained
// steps that fall behind the new window. It never moves the window backwards: a
// step below the current newest accepted step is rejected with
// ErrStepOutOfWindow.
func (w *ReplayWindow) Advance(user string, step int64) (WindowView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	userEntry, ok := w.users[user]
	if !ok {
		return WindowView{}, ErrUserUnknown
	}
	if step < userEntry.lastStep {
		return WindowView{}, ErrStepOutOfWindow
	}

	userEntry.lastStep = step
	userEntry.stamp.LastStep = step
	newStart, _ := windowBounds(step, w.cfg.WindowSteps)
	kept := userEntry.order[:0]
	for _, shell := range userEntry.order {
		if !shell.pruned && shell.record.Step < newStart {
			delete(userEntry.steps, shell.record.Step)
			shell.owner = nil
			w.stats.Steps--
			w.stats.Pruned++
			continue
		}
		kept = append(kept, shell)
	}
	userEntry.order = kept
	userEntry.stamp.Steps = len(userEntry.steps)

	start, end := windowBounds(step, w.cfg.WindowSteps)
	return WindowView{
		User:        user,
		LastStep:    step,
		StartStep:   start,
		EndStep:     end,
		StepSeconds: w.cfg.StepSeconds,
	}, nil
}

// DropSteps prunes every retained step of one user that is older than before
// and reports how many were pruned. Pruned steps stop blocking replay but their
// shells stay retained until Sweep frees them.
func (w *ReplayWindow) DropSteps(user string, before int64) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	userEntry, ok := w.users[user]
	if !ok {
		return 0, ErrUserUnknown
	}
	pruned := 0
	for _, shell := range userEntry.order {
		if shell.pruned {
			continue
		}
		if shell.record.Step < before {
			shell.pruned = true
			delete(userEntry.steps, shell.record.Step)
			w.sweepQueue = append(w.sweepQueue, shell)
			w.stats.Pruned++
			pruned++
		}
	}
	userEntry.stamp.Steps = len(userEntry.steps)
	return pruned, nil
}

// UserStamp returns the retained-step counters of one user. An unknown user is
// rejected with ErrUserUnknown.
func (w *ReplayWindow) UserStamp(user string) (UserStamp, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	userEntry, ok := w.users[user]
	if !ok {
		return UserStamp{}, ErrUserUnknown
	}
	stamp := userEntry.stamp
	stamp.Steps = len(userEntry.steps)
	return stamp, nil
}

// UsedSteps lists the retained steps of one user newest first. A limit below
// one returns an empty list; an unknown user is rejected with ErrUserUnknown.
func (w *ReplayWindow) UsedSteps(user string, limit int) ([]StepRecord, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	userEntry, ok := w.users[user]
	if !ok {
		return nil, ErrUserUnknown
	}
	if limit < 1 {
		return []StepRecord{}, nil
	}
	records := make([]StepRecord, 0, minInt(limit, len(userEntry.steps)))
	for i := len(userEntry.order) - 1; i >= 0 && len(records) < limit; i-- {
		shell := userEntry.order[i]
		if shell.pruned {
			continue
		}
		records = append(records, shell.record)
	}
	return records, nil
}

// RecentUsers lists user stamps newest activity first. A limit below one
// returns an empty list.
func (w *ReplayWindow) RecentUsers(limit int) ([]UserStamp, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if limit < 1 {
		return []UserStamp{}, nil
	}
	entries := make([]*userEntry, 0, len(w.users))
	for _, userEntry := range w.users {
		entries = append(entries, userEntry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].lastSeq != entries[j].lastSeq {
			return entries[i].lastSeq > entries[j].lastSeq
		}
		return entries[i].stamp.User < entries[j].stamp.User
	})
	if limit > len(entries) {
		limit = len(entries)
	}
	stamps := make([]UserStamp, 0, limit)
	for _, userEntry := range entries[:limit] {
		stamp := userEntry.stamp
		stamp.Steps = len(userEntry.steps)
		stamps = append(stamps, stamp)
	}
	return stamps, nil
}

// Window returns the current acceptable step range of one user. An unknown
// user is rejected with ErrUserUnknown.
func (w *ReplayWindow) Window(user string) (WindowView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	userEntry, ok := w.users[user]
	if !ok {
		return WindowView{}, ErrUserUnknown
	}
	start, end := windowBounds(userEntry.lastStep, w.cfg.WindowSteps)
	return WindowView{
		User:        user,
		LastStep:    userEntry.lastStep,
		StartStep:   start,
		EndStep:     end,
		StepSeconds: w.cfg.StepSeconds,
	}, nil
}

// UserCount returns the number of registered users.
func (w *ReplayWindow) UserCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.users)
}

// StepCount returns the number of retained step shells, including pruned shells
// that Sweep has not freed.
func (w *ReplayWindow) StepCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.stats.Steps
}

// Capacity returns the effective user ceiling.
func (w *ReplayWindow) Capacity() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg.MaxUsers
}

// Sequence returns the acceptance sequence of the most recently accepted step,
// zero when no step was ever accepted.
func (w *ReplayWindow) Sequence() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.sequence
}

// Sweep frees up to SweepBatch pruned step shells oldest first. Only pruned
// shells are freed; used steps, user entries and the acceptance sequence are
// kept. The completed call reports the freed shells, the remaining pruned
// shells and the user count.
func (w *ReplayWindow) Sweep() (SweepResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	batch := w.cfg.SweepBatch
	freed := 0
	queue := w.sweepQueue
	write := 0
	for _, shell := range queue {
		if shell.owner == nil || !shell.pruned {
			// Orphaned by DropUser or already released; drop the queue slot.
			continue
		}
		if freed >= batch {
			queue[write] = shell
			write++
			continue
		}
		removeOrderShellLocked(shell.owner, shell)
		w.stats.Steps--
		w.stats.Swept++
		shell.owner = nil
		shell.pruned = false
		freed++
	}
	w.sweepQueue = queue[:write]

	return SweepResult{
		Freed:     freed,
		Remaining: len(w.sweepQueue),
		Users:     len(w.users),
	}, nil
}

// compactSweepQueueLocked drops queue slots whose shells were orphaned by
// DropUser.
func (w *ReplayWindow) compactSweepQueueLocked() {
	queue := w.sweepQueue
	write := 0
	for _, shell := range queue {
		if shell.owner != nil && shell.pruned {
			queue[write] = shell
			write++
		}
	}
	w.sweepQueue = queue[:write]
}

// removeOrderShellLocked removes one shell pointer from its user's acceptance
// order.
func removeOrderShellLocked(userEntry *userEntry, target *stepEntry) {
	for i, shell := range userEntry.order {
		if shell == target {
			userEntry.order = append(userEntry.order[:i], userEntry.order[i+1:]...)
			return
		}
	}
}

// Stats returns the counters and current gauges of the window.
func (w *ReplayWindow) Stats() Stats {
	w.mu.Lock()
	defer w.mu.Unlock()
	stats := w.stats
	stats.Users = len(w.users)
	stats.Capacity = w.cfg.MaxUsers
	stats.Sequence = w.sequence
	return stats
}

// Check verifies that the user index, the used-step ledger, the retention order
// and the counters agree with each other. Any disagreement is reported as
// ErrInconsistent.
func (w *ReplayWindow) Check() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.checkLocked(); err != nil {
		return fmt.Errorf("%w: %v", ErrInconsistent, err)
	}
	return nil
}

// checkLocked runs the internal accounting invariants. The caller holds w.mu.
func (w *ReplayWindow) checkLocked() error {
	if w.cfg.MaxUsers < len(w.users) {
		return fmt.Errorf("user count %d exceeds ceiling %d", len(w.users), w.cfg.MaxUsers)
	}
	queued := make(map[*stepEntry]struct{}, len(w.sweepQueue))
	for _, shell := range w.sweepQueue {
		queued[shell] = struct{}{}
	}
	globalSequences := make(map[uint64]string)
	totalShells := 0
	queuedPruned := 0
	for userID, userEntry := range w.users {
		if userEntry == nil {
			return fmt.Errorf("nil entry for user %q", userID)
		}
		if userEntry.stamp.User != userID {
			return fmt.Errorf("stamp user %q does not match index key %q", userEntry.stamp.User, userID)
		}
		if userEntry.stamp.Steps != len(userEntry.steps) {
			return fmt.Errorf("user %q stamp steps %d != index %d", userID, userEntry.stamp.Steps, len(userEntry.steps))
		}
		activeSteps := make(map[int64]struct{}, len(userEntry.steps))
		activeInOrder := 0
		for i, shell := range userEntry.order {
			if shell == nil {
				return fmt.Errorf("user %q has nil shell at order index %d", userID, i)
			}
			if shell.owner != userEntry {
				return fmt.Errorf("user %q shell owner pointer mismatch", userID)
			}
			if shell.record.User != userID {
				return fmt.Errorf("shell record user %q does not match %q", shell.record.User, userID)
			}
			if shell.record.Sequence == 0 {
				return fmt.Errorf("user %q shell at step %d has zero sequence", userID, shell.record.Step)
			}
			if other, duplicate := globalSequences[shell.record.Sequence]; duplicate {
				return fmt.Errorf("sequence %d shared by %q and %q", shell.record.Sequence, other, userID)
			}
			globalSequences[shell.record.Sequence] = userID
			totalShells++
			if shell.pruned {
				if _, blocking := userEntry.steps[shell.record.Step]; blocking {
					return fmt.Errorf("user %q pruned step %d still blocks replay", userID, shell.record.Step)
				}
				if _, ok := queued[shell]; !ok {
					return fmt.Errorf("user %q pruned shell at step %d not queued for sweep", userID, shell.record.Step)
				}
				queuedPruned++
				continue
			}
			activeInOrder++
			indexed, ok := userEntry.steps[shell.record.Step]
			if !ok || indexed != shell {
				return fmt.Errorf("user %q active shell at step %d not indexed exactly once", userID, shell.record.Step)
			}
			if _, duplicate := activeSteps[shell.record.Step]; duplicate {
				return fmt.Errorf("user %q has duplicate active step %d", userID, shell.record.Step)
			}
			activeSteps[shell.record.Step] = struct{}{}
			if _, isQueued := queued[shell]; isQueued {
				return fmt.Errorf("user %q active shell at step %d is in sweep queue", userID, shell.record.Step)
			}
		}
		if activeInOrder != len(userEntry.steps) {
			return fmt.Errorf("user %q active order shells %d != step index %d", userID, activeInOrder, len(userEntry.steps))
		}
	}
	if totalShells != w.stats.Steps {
		return fmt.Errorf("ledger shells %d != stats.Steps %d", totalShells, w.stats.Steps)
	}
	if len(w.sweepQueue) != queuedPruned {
		return fmt.Errorf("sweep queue length %d != pruned shells %d", len(w.sweepQueue), queuedPruned)
	}
	if w.sequence != w.stats.Accepted {
		return fmt.Errorf("sequence %d != accepted counter %d", w.sequence, w.stats.Accepted)
	}
	return nil
}

// snapshotFormat and snapshotVersion identify the opaque frozen image.
const (
	snapshotFormat  = "gsb-batch68-totp-replay-window"
	snapshotVersion = 1
)

// snapshotEnvelope wraps the checksummed frozen state.
type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	State    json.RawMessage `json:"state"`
}

// snapshotShell is one persisted step shell.
type snapshotShell struct {
	Record StepRecord `json:"record"`
	Pruned bool       `json:"pruned"`
}

// snapshotUser is one user with its anchor, stamp and acceptance-order shells.
type snapshotUser struct {
	User     string          `json:"user"`
	LastStep int64           `json:"last_step"`
	LastSeq  uint64          `json:"last_seq"`
	Stamp    UserStamp       `json:"stamp"`
	Shells   []snapshotShell `json:"shells"`
}

// snapshotRef points at one shell inside snapshotState.Users.
type snapshotRef struct {
	User  int `json:"user"`
	Shell int `json:"shell"`
}

// snapshotState is the self-contained frozen ledger.
type snapshotState struct {
	Version  int            `json:"version"`
	Config   Config         `json:"config"`
	Sequence uint64         `json:"sequence"`
	Stats    Stats          `json:"stats"`
	Users    []snapshotUser `json:"users"`
	Queue    []snapshotRef  `json:"queue"`
}

// Snapshot returns one opaque, self-contained image of the window: the
// effective configuration, the acceptance sequence, every user with its window
// anchor, every retained and pruned step shell and the counters. A window
// restored from the image answers every verification and continues every
// acceptance exactly like the source window.
func (w *ReplayWindow) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	userIDs := make([]string, 0, len(w.users))
	for userID := range w.users {
		userIDs = append(userIDs, userID)
	}
	sort.Strings(userIDs)

	state := snapshotState{
		Version:  snapshotVersion,
		Config:   w.cfg,
		Sequence: w.sequence,
		Stats:    w.stats,
		Users:    make([]snapshotUser, 0, len(userIDs)),
		Queue:    make([]snapshotRef, 0, len(w.sweepQueue)),
	}
	state.Stats.Users = len(userIDs)
	state.Stats.Steps = w.stats.Steps
	state.Stats.Capacity = w.cfg.MaxUsers
	state.Stats.Sequence = w.sequence

	userIndex := make(map[string]int, len(userIDs))
	shellPositions := make([]map[*stepEntry]int, len(userIDs))
	for ui, userID := range userIDs {
		userEntry := w.users[userID]
		userIndex[userID] = ui
		dto := snapshotUser{
			User:     userID,
			LastStep: userEntry.lastStep,
			LastSeq:  userEntry.lastSeq,
			Stamp:    userEntry.stamp,
			Shells:   make([]snapshotShell, 0, len(userEntry.order)),
		}
		positions := make(map[*stepEntry]int, len(userEntry.order))
		for si, shell := range userEntry.order {
			positions[shell] = si
			dto.Shells = append(dto.Shells, snapshotShell{
				Record: shell.record,
				Pruned: shell.pruned,
			})
		}
		shellPositions[ui] = positions
		state.Users = append(state.Users, dto)
	}
	for _, shell := range w.sweepQueue {
		if shell.owner == nil {
			continue
		}
		ui, ok := userIndex[shell.owner.stamp.User]
		if !ok {
			return nil, ErrInconsistent
		}
		si, ok := shellPositions[ui][shell]
		if !ok {
			return nil, ErrInconsistent
		}
		state.Queue = append(state.Queue, snapshotRef{User: ui, Shell: si})
	}

	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(stateJSON)
	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		State:    json.RawMessage(stateJSON),
	}
	return json.Marshal(envelope)
}

// Restore validates a snapshot in full and only then replaces the window state.
// A nil, truncated, corrupted or internally inconsistent image is rejected with
// ErrBadSnapshot and leaves the window unchanged.
func (w *ReplayWindow) Restore(data []byte) error {
	restored, err := decodeSnapshot(data)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = restored.cfg
	w.sequence = restored.sequence
	w.users = restored.users
	w.sweepQueue = restored.sweepQueue
	w.stats = restored.stats
	w.stats.Restores++
	return nil
}

// decodeSnapshot parses, checksum-verifies and cross-validates an image and
// builds a detached ready-to-use window. It never touches the receiver.
func decodeSnapshot(data []byte) (*ReplayWindow, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty image", ErrBadSnapshot)
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("%w: envelope: %v", ErrBadSnapshot, err)
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported format or version", ErrBadSnapshot)
	}
	if len(envelope.Checksum) != hex.EncodedLen(sha256.Size) || len(envelope.State) == 0 {
		return nil, fmt.Errorf("%w: missing checksum or state", ErrBadSnapshot)
	}
	sum := sha256.Sum256(envelope.State)
	expected := hex.EncodeToString(sum[:])
	if envelope.Checksum != expected {
		return nil, fmt.Errorf("%w: checksum mismatch", ErrBadSnapshot)
	}

	var state snapshotState
	if err := json.Unmarshal(envelope.State, &state); err != nil {
		return nil, fmt.Errorf("%w: state: %v", ErrBadSnapshot, err)
	}
	if state.Version != snapshotVersion {
		return nil, fmt.Errorf("%w: unsupported state version", ErrBadSnapshot)
	}
	if err := validateWindowConfig(state.Config); err != nil {
		return nil, fmt.Errorf("%w: config: %v", ErrBadSnapshot, err)
	}
	if len(state.Users) != state.Stats.Users {
		return nil, fmt.Errorf("%w: user gauge mismatch", ErrBadSnapshot)
	}
	if state.Sequence != state.Stats.Accepted {
		return nil, fmt.Errorf("%w: sequence/accepted mismatch", ErrBadSnapshot)
	}
	if state.Config.MaxUsers < len(state.Users) {
		return nil, fmt.Errorf("%w: user count above ceiling", ErrBadSnapshot)
	}

	restored := &ReplayWindow{
		cfg:      state.Config,
		sequence: state.Sequence,
		users:    make(map[string]*userEntry, len(state.Users)),
		stats:    state.Stats,
	}
	seenUsers := make(map[string]struct{}, len(state.Users))
	totalShells := 0
	prunedShells := 0
	for ui, dto := range state.Users {
		if !validUserID(dto.User) {
			return nil, fmt.Errorf("%w: invalid user %q", ErrBadSnapshot, dto.User)
		}
		if _, duplicate := seenUsers[dto.User]; duplicate {
			return nil, fmt.Errorf("%w: duplicate user %q", ErrBadSnapshot, dto.User)
		}
		seenUsers[dto.User] = struct{}{}
		if dto.Stamp.User != dto.User {
			return nil, fmt.Errorf("%w: stamp user mismatch for %q", ErrBadSnapshot, dto.User)
		}
		entry := &userEntry{
			stamp:    dto.Stamp,
			lastStep: dto.LastStep,
			lastSeq:  dto.LastSeq,
			steps:    make(map[int64]*stepEntry, len(dto.Shells)),
			order:    make([]*stepEntry, 0, len(dto.Shells)),
		}
		for si, shellDTO := range dto.Shells {
			if shellDTO.Record.User != dto.User {
				return nil, fmt.Errorf("%w: shell %d user mismatch in %q", ErrBadSnapshot, si, dto.User)
			}
			if shellDTO.Record.Sequence == 0 {
				return nil, fmt.Errorf("%w: zero sequence in %q", ErrBadSnapshot, dto.User)
			}
			shell := &stepEntry{record: shellDTO.Record, pruned: shellDTO.Pruned, owner: entry}
			entry.order = append(entry.order, shell)
			totalShells++
			if shellDTO.Pruned {
				prunedShells++
			} else {
				if _, exists := entry.steps[shellDTO.Record.Step]; exists {
					return nil, fmt.Errorf("%w: duplicate active step %d for %q", ErrBadSnapshot, shellDTO.Record.Step, dto.User)
				}
				entry.steps[shellDTO.Record.Step] = shell
			}
		}
		entry.stamp.Steps = len(entry.steps)
		restored.users[dto.User] = entry
		_ = ui
	}
	if totalShells != state.Stats.Steps {
		return nil, fmt.Errorf("%w: shell count %d != stats steps %d", ErrBadSnapshot, totalShells, state.Stats.Steps)
	}
	if len(state.Queue) != prunedShells {
		return nil, fmt.Errorf("%w: queue refs %d != pruned shells %d", ErrBadSnapshot, len(state.Queue), prunedShells)
	}
	queued := make(map[*stepEntry]struct{}, len(state.Queue))
	for _, ref := range state.Queue {
		if ref.User < 0 || ref.User >= len(state.Users) {
			return nil, fmt.Errorf("%w: queue user index out of range", ErrBadSnapshot)
		}
		dto := state.Users[ref.User]
		if ref.Shell < 0 || ref.Shell >= len(dto.Shells) {
			return nil, fmt.Errorf("%w: queue shell index out of range", ErrBadSnapshot)
		}
		if !dto.Shells[ref.Shell].Pruned {
			return nil, fmt.Errorf("%w: queue references active shell", ErrBadSnapshot)
		}
		entry := restored.users[dto.User]
		shell := entry.order[ref.Shell]
		if _, duplicate := queued[shell]; duplicate {
			return nil, fmt.Errorf("%w: duplicate queue reference", ErrBadSnapshot)
		}
		queued[shell] = struct{}{}
		restored.sweepQueue = append(restored.sweepQueue, shell)
	}

	if err := restored.checkLocked(); err != nil {
		return nil, fmt.Errorf("%w: inconsistent image: %v", ErrBadSnapshot, err)
	}
	return restored, nil
}

// minInt returns the smaller of two integers.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// normalizeWindowConfig clips a configuration into the documented bounds.
func normalizeWindowConfig(cfg Config) Config {
	if cfg.StepSeconds <= 0 {
		cfg.StepSeconds = DefaultStepSeconds
	}
	if cfg.StepSeconds > MaxStepSeconds {
		cfg.StepSeconds = MaxStepSeconds
	}
	if cfg.WindowSteps <= 0 {
		cfg.WindowSteps = DefaultWindowSteps
	}
	if cfg.WindowSteps > MaxWindowSteps {
		cfg.WindowSteps = MaxWindowSteps
	}
	if cfg.MaxUsers <= 0 {
		cfg.MaxUsers = DefaultMaxUsers
	}
	if cfg.MaxUsers > MaxUsers {
		cfg.MaxUsers = MaxUsers
	}
	if cfg.MaxStepsPerUser <= 0 {
		cfg.MaxStepsPerUser = DefaultStepsPerUser
	}
	if cfg.MaxStepsPerUser > MaxStepsPerUser {
		cfg.MaxStepsPerUser = MaxStepsPerUser
	}
	if cfg.SweepBatch <= 0 {
		cfg.SweepBatch = DefaultSweepBatch
	}
	if cfg.SweepBatch > MaxSweepBatch {
		cfg.SweepBatch = MaxSweepBatch
	}
	return cfg
}

// validateWindowConfig reports whether a configuration is inside the hard
// bounds.
func validateWindowConfig(cfg Config) error {
	if cfg.StepSeconds < MinStepSeconds || cfg.StepSeconds > MaxStepSeconds {
		return ErrBadConfig
	}
	if cfg.WindowSteps < 0 || cfg.WindowSteps > MaxWindowSteps {
		return ErrBadConfig
	}
	if cfg.MaxUsers < 1 || cfg.MaxUsers > MaxUsers {
		return ErrBadConfig
	}
	if cfg.MaxStepsPerUser < 1 || cfg.MaxStepsPerUser > MaxStepsPerUser {
		return ErrBadConfig
	}
	if cfg.SweepBatch < 1 || cfg.SweepBatch > MaxSweepBatch {
		return ErrBadConfig
	}
	return nil
}

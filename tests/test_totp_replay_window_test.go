package task

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-totp-replay-window"
)

func windowTestConfig() impl.Config {
	return impl.Config{
		StepSeconds:     30,
		WindowSteps:     1,
		MaxUsers:        100,
		MaxStepsPerUser: 8,
		SweepBatch:      8,
	}
}

func windowUser(i int) string {
	return fmt.Sprintf("user-%02d", i)
}

func mustRegister(t *testing.T, w *impl.ReplayWindow, user string, at int64) {
	t.Helper()
	if _, err := w.RegisterUser(user, at); err != nil {
		t.Fatalf("RegisterUser(%q, %d) failed: %v", user, at, err)
	}
}

func mustVerify(t *testing.T, w *impl.ReplayWindow, user, code string, at int64) impl.VerifyResult {
	t.Helper()
	result, err := w.Verify(user, code, at)
	if err != nil {
		t.Fatalf("Verify(%q, %q, %d) failed: %v", user, code, at, err)
	}
	return result
}

func TestConstructorClipsZeroConfig(t *testing.T) {
	w := impl.NewReplayWindow(impl.Config{})
	want := impl.Config{
		StepSeconds:     30,
		WindowSteps:     1,
		MaxUsers:        100000,
		MaxStepsPerUser: 32,
		SweepBatch:      4096,
	}
	if got := w.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
	if got := w.Capacity(); got != 100000 {
		t.Fatalf("Capacity() = %d, want 100000", got)
	}
	if w.UserCount() != 0 || w.StepCount() != 0 || w.Sequence() != 0 {
		t.Fatalf("fresh window reports users %d, steps %d, sequence %d; want all zero",
			w.UserCount(), w.StepCount(), w.Sequence())
	}
	if err := w.Configure(windowTestConfig()); err != nil {
		t.Fatalf("Configure(valid) = %v, want nil", err)
	}
}

func TestConfigureRejectsOutOfRange(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	cases := []impl.Config{
		{StepSeconds: impl.MaxStepSeconds + 1, WindowSteps: 1, MaxUsers: 8, MaxStepsPerUser: 4, SweepBatch: 4},
		{StepSeconds: 30, WindowSteps: impl.MaxWindowSteps + 1, MaxUsers: 8, MaxStepsPerUser: 4, SweepBatch: 4},
		{StepSeconds: 30, WindowSteps: 1, MaxUsers: 0, MaxStepsPerUser: 4, SweepBatch: 4},
		{StepSeconds: 30, WindowSteps: 1, MaxUsers: 8, MaxStepsPerUser: 0, SweepBatch: 4},
		{StepSeconds: 30, WindowSteps: 1, MaxUsers: 8, MaxStepsPerUser: 4, SweepBatch: 0},
	}
	for _, cfg := range cases {
		if err := w.Configure(cfg); !errors.Is(err, impl.ErrBadConfig) {
			t.Fatalf("Configure(%+v) = %v, want %v", cfg, err, impl.ErrBadConfig)
		}
	}
}

func TestConfigureRejectsUserCeilingBelowUsage(t *testing.T) {
	cfg := windowTestConfig()
	cfg.MaxUsers = 8
	w := impl.NewReplayWindow(cfg)
	for i := 1; i <= 4; i++ {
		mustRegister(t, w, windowUser(i), 0)
	}
	cfg.MaxUsers = 3
	if err := w.Configure(cfg); !errors.Is(err, impl.ErrBudgetBelowUsage) {
		t.Fatalf("Configure(ceiling below users) = %v, want %v", err, impl.ErrBudgetBelowUsage)
	}
}

func TestVerifyAcceptsCodeAtCurrentStep(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	mustRegister(t, w, "alice", 3005)

	result := mustVerify(t, w, "alice", "123456", 3005)
	if result.User != "alice" || result.Step != 100 || result.Drift != 0 || result.Sequence != 1 {
		t.Fatalf("Verify() = %+v, want alice at step 100, drift 0, sequence 1", result)
	}
	if result.AcceptedAt != 3005 || result.WindowStart != 99 || result.WindowEnd != 101 {
		t.Fatalf("Verify() window = [%d,%d] accepted %d, want [99,101] accepted 3005",
			result.WindowStart, result.WindowEnd, result.AcceptedAt)
	}

	stamp, err := w.UserStamp("alice")
	if err != nil {
		t.Fatalf("UserStamp() failed: %v", err)
	}
	if stamp.Accepted != 1 || stamp.Steps != 1 || stamp.LastStep != 100 || stamp.LastAt != 3005 {
		t.Fatalf("UserStamp() = %+v, want one accepted step 100 at 3005", stamp)
	}
	stats := w.Stats()
	if stats.Registered != 1 || stats.Accepted != 1 || stats.Users != 1 || stats.Steps != 1 || stats.Sequence != 1 {
		t.Fatalf("stats = %+v, want one user with one accepted step", stats)
	}
}

func TestVerifyRejectsReplayedStep(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	mustRegister(t, w, "alice", 3000)
	mustVerify(t, w, "alice", "123456", 3000)

	if _, err := w.Verify("alice", "654321", 3010); !errors.Is(err, impl.ErrStepReplayed) {
		t.Fatalf("Verify(same step) = %v, want %v", err, impl.ErrStepReplayed)
	}
	if got := w.Sequence(); got != 1 {
		t.Fatalf("Sequence() = %d, want 1", got)
	}
	if got := w.StepCount(); got != 1 {
		t.Fatalf("StepCount() = %d, want 1", got)
	}
	stats := w.Stats()
	if stats.Accepted != 1 || stats.Replayed != 1 {
		t.Fatalf("stats = %+v, want one acceptance and one replay", stats)
	}
	stamp, err := w.UserStamp("alice")
	if err != nil || stamp.Replayed != 1 || stamp.Steps != 1 {
		t.Fatalf("UserStamp() = %+v/%v, want one replay and one retained step", stamp, err)
	}
}

func TestMarkStepAcceptsWithinDriftWindow(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	mustRegister(t, w, "alice", 3000)

	first, err := w.MarkStep("alice", 100, 3000)
	if err != nil {
		t.Fatalf("MarkStep(100) failed: %v", err)
	}
	if first.Step != 100 || first.Drift != 0 || first.Sequence != 1 {
		t.Fatalf("MarkStep(100) = %+v, want step 100, drift 0, sequence 1", first)
	}
	second, err := w.MarkStep("alice", 99, 3005)
	if err != nil {
		t.Fatalf("MarkStep(99) failed: %v", err)
	}
	if second.Step != 99 || second.Drift != -1 || second.Sequence != 2 {
		t.Fatalf("MarkStep(99) = %+v, want step 99, drift -1, sequence 2", second)
	}
	if _, err := w.MarkStep("alice", 97, 3010); !errors.Is(err, impl.ErrStepOutOfWindow) {
		t.Fatalf("MarkStep(97) = %v, want %v", err, impl.ErrStepOutOfWindow)
	}
	view, err := w.Window("alice")
	if err != nil {
		t.Fatalf("Window() failed: %v", err)
	}
	if view.LastStep != 100 || view.StartStep != 99 || view.EndStep != 101 || view.StepSeconds != 30 {
		t.Fatalf("Window() = %+v, want last 100, range [99,101], step width 30", view)
	}
}

func TestPeekDoesNotConsumeStep(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	mustRegister(t, w, "alice", 3000)

	view, err := w.Peek("alice", "123456", 3005)
	if err != nil {
		t.Fatalf("Peek(fresh) failed: %v", err)
	}
	if view.Step != 100 || view.Drift != 0 || view.State != impl.StepFresh || view.WindowStart != 99 || view.WindowEnd != 101 {
		t.Fatalf("Peek(fresh) = %+v, want fresh step 100 in [99,101]", view)
	}
	if got := w.Sequence(); got != 0 {
		t.Fatalf("Sequence() after peek = %d, want 0", got)
	}
	mustVerify(t, w, "alice", "123456", 3005)
	view, err = w.Peek("alice", "123456", 3005)
	if err != nil {
		t.Fatalf("Peek(used) failed: %v", err)
	}
	if view.State != impl.StepUsed {
		t.Fatalf("Peek(used) state = %v, want %v", view.State, impl.StepUsed)
	}
	stats := w.Stats()
	if stats.Peeked != 2 || stats.Accepted != 1 {
		t.Fatalf("stats = %+v, want two peeks and one acceptance", stats)
	}
}

func TestDropUserFreesSteps(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	mustRegister(t, w, "alice", 3000)
	mustRegister(t, w, "bob", 3000)
	mustVerify(t, w, "alice", "123456", 3000)

	freed, err := w.DropUser("alice")
	if err != nil {
		t.Fatalf("DropUser() failed: %v", err)
	}
	if freed != 1 {
		t.Fatalf("DropUser() = %d, want 1", freed)
	}
	if _, err := w.UserStamp("alice"); !errors.Is(err, impl.ErrUserUnknown) {
		t.Fatalf("UserStamp(dropped) = %v, want %v", err, impl.ErrUserUnknown)
	}
	if got := w.UserCount(); got != 1 {
		t.Fatalf("UserCount() = %d, want 1", got)
	}
	if got := w.StepCount(); got != 0 {
		t.Fatalf("StepCount() = %d, want 0", got)
	}
	stats := w.Stats()
	if stats.Dropped != 1 || stats.Users != 1 || stats.Steps != 0 {
		t.Fatalf("stats = %+v, want one dropped user and no retained steps", stats)
	}
}

func TestRegisterRejectsInvalidUser(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	cases := []string{
		"",
		strings.Repeat("u", impl.MaxUserIDBytes+1),
		"bad user",
		"user/name",
	}
	for _, user := range cases {
		if _, err := w.RegisterUser(user, 0); !errors.Is(err, impl.ErrInvalidUser) {
			t.Fatalf("RegisterUser(%q) = %v, want %v", user, err, impl.ErrInvalidUser)
		}
	}
	if _, err := w.RegisterBatch([]string{"ok-1", ""}, 0); !errors.Is(err, impl.ErrInvalidUser) {
		t.Fatalf("RegisterBatch(invalid) = %v, want %v", err, impl.ErrInvalidUser)
	}
	stats := w.Stats()
	if stats.Invalid != uint64(len(cases)+1) || stats.Registered != 0 || stats.Users != 0 {
		t.Fatalf("stats = %+v, want rejected identifiers only", stats)
	}
}

func TestVerifyRejectsMalformedCode(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	mustRegister(t, w, "alice", 3000)
	cases := []string{
		"",
		"12345",
		"1234567",
		"12a456",
		"123 56",
	}
	for _, code := range cases {
		if _, err := w.Verify("alice", code, 3000); !errors.Is(err, impl.ErrInvalidCode) {
			t.Fatalf("Verify(%q) = %v, want %v", code, err, impl.ErrInvalidCode)
		}
	}
	if _, err := w.Peek("alice", strings.Repeat("9", impl.CodeDigits+1), 3000); !errors.Is(err, impl.ErrInvalidCode) {
		t.Fatalf("Peek(invalid) = %v, want %v", err, impl.ErrInvalidCode)
	}
	stats := w.Stats()
	if stats.Invalid != uint64(len(cases)+1) || stats.Accepted != 0 || stats.Sequence != 0 {
		t.Fatalf("stats = %+v, want rejected codes only", stats)
	}
}

func TestVerifyRejectsUnknownUser(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	if _, err := w.Verify("ghost", "123456", 0); !errors.Is(err, impl.ErrUserUnknown) {
		t.Fatalf("Verify(unknown) = %v, want %v", err, impl.ErrUserUnknown)
	}
	if _, err := w.Peek("ghost", "123456", 0); !errors.Is(err, impl.ErrUserUnknown) {
		t.Fatalf("Peek(unknown) = %v, want %v", err, impl.ErrUserUnknown)
	}
	if _, err := w.Window("ghost"); !errors.Is(err, impl.ErrUserUnknown) {
		t.Fatalf("Window(unknown) = %v, want %v", err, impl.ErrUserUnknown)
	}
	if got := w.UserCount(); got != 0 {
		t.Fatalf("UserCount() = %d, want 0", got)
	}
}

func TestUserCeilingRejectsRegistration(t *testing.T) {
	cfg := windowTestConfig()
	cfg.MaxUsers = 4
	w := impl.NewReplayWindow(cfg)
	stamps, err := w.RegisterBatch([]string{"u1", "u2", "u3", "u4"}, 0)
	if err != nil {
		t.Fatalf("RegisterBatch() failed: %v", err)
	}
	if len(stamps) != 4 {
		t.Fatalf("len(stamps) = %d, want 4", len(stamps))
	}
	if _, err := w.RegisterUser("u5", 0); !errors.Is(err, impl.ErrUserBudget) {
		t.Fatalf("RegisterUser(fifth) = %v, want %v", err, impl.ErrUserBudget)
	}
	if got := w.UserCount(); got != 4 {
		t.Fatalf("UserCount() = %d, want 4", got)
	}
	stats := w.Stats()
	if stats.Registered != 4 || stats.Capacity != 4 {
		t.Fatalf("stats = %+v, want four registered users and capacity 4", stats)
	}
}

func TestStepRetentionKeepsNewest(t *testing.T) {
	cfg := windowTestConfig()
	cfg.WindowSteps = 10
	cfg.MaxStepsPerUser = 3
	w := impl.NewReplayWindow(cfg)
	mustRegister(t, w, "alice", 0)
	for step := int64(10); step <= 13; step++ {
		if _, err := w.MarkStep("alice", step, step*30); err != nil {
			t.Fatalf("MarkStep(%d) failed: %v", step, err)
		}
	}
	records, err := w.UsedSteps("alice", 10)
	if err != nil {
		t.Fatalf("UsedSteps() failed: %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("len(records) = %d, want 3", len(records))
	}
	for i, wantStep := range []int64{13, 12, 11} {
		if records[i].Step != wantStep {
			t.Fatalf("records[%d].Step = %d, want %d", i, records[i].Step, wantStep)
		}
	}
	stamp, err := w.UserStamp("alice")
	if err != nil {
		t.Fatalf("UserStamp() failed: %v", err)
	}
	if stamp.Accepted != 4 || stamp.Steps != 3 || stamp.LastStep != 13 || stamp.LastAt != 390 {
		t.Fatalf("UserStamp() = %+v, want four accepted, three retained, last step 13", stamp)
	}
	stats := w.Stats()
	if stats.Accepted != 4 || stats.Pruned != 1 || stats.Steps != 3 {
		t.Fatalf("stats = %+v, want four accepted with one pruned shell", stats)
	}
}

func TestSnapshotRestorePreservesWindow(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	mustRegister(t, w, "alice", 3000)
	if _, err := w.MarkStep("alice", 100, 3000); err != nil {
		t.Fatalf("MarkStep(100) failed: %v", err)
	}
	if _, err := w.MarkStep("alice", 101, 3030); err != nil {
		t.Fatalf("MarkStep(101) failed: %v", err)
	}

	snapshot, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() failed: %v", err)
	}
	if len(snapshot) == 0 {
		t.Fatalf("Snapshot() returned an empty image")
	}

	mustRegister(t, w, "bob", 3060)
	if _, err := w.MarkStep("alice", 102, 3060); err != nil {
		t.Fatalf("MarkStep(102) after snapshot failed: %v", err)
	}

	if err := w.Restore(snapshot); err != nil {
		t.Fatalf("Restore(snapshot) failed: %v", err)
	}
	if got := w.Sequence(); got != 2 {
		t.Fatalf("Sequence() after restore = %d, want 2", got)
	}
	if got := w.UserCount(); got != 1 {
		t.Fatalf("UserCount() after restore = %d, want 1", got)
	}
	if got := w.StepCount(); got != 2 {
		t.Fatalf("StepCount() after restore = %d, want 2", got)
	}
	if _, err := w.Verify("alice", "111111", 3030); !errors.Is(err, impl.ErrStepReplayed) {
		t.Fatalf("Verify(restored step 101) = %v, want %v", err, impl.ErrStepReplayed)
	}
	result, err := w.Verify("alice", "222222", 3060)
	if err != nil {
		t.Fatalf("Verify(step 102) after restore failed: %v", err)
	}
	if result.Step != 102 || result.Sequence != 3 {
		t.Fatalf("Verify(step 102) = %+v, want step 102 and sequence 3", result)
	}
	stats := w.Stats()
	if stats.Accepted != 3 || stats.Restores != 1 || stats.Users != 1 {
		t.Fatalf("stats = %+v, want restored counters continued by one acceptance", stats)
	}

	if err := w.Restore([]byte("broken image")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("Restore(broken) = %v, want %v", err, impl.ErrBadSnapshot)
	}
	if got := w.Sequence(); got != 3 {
		t.Fatalf("Sequence() after broken restore = %d, want 3", got)
	}
}

func TestConcurrentDistinctUsersVerifyOnce(t *testing.T) {
	w := impl.NewReplayWindow(windowTestConfig())
	const workers = 32
	for i := 0; i < workers; i++ {
		mustRegister(t, w, windowUser(i), 3000)
	}

	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := w.Verify(windowUser(i), "123456", int64(3000+i)); err != nil {
				errs <- fmt.Errorf("Verify(%q): %w", windowUser(i), err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	if failed := len(errs); failed != 0 {
		t.Fatalf("%d concurrent verifications failed: %v", failed, <-errs)
	}

	stats := w.Stats()
	if stats.Registered != workers || stats.Accepted != workers || stats.Users != workers || stats.Sequence != workers {
		t.Fatalf("stats = %+v, want %d acceptances across %d users", stats, workers, workers)
	}
	sequences := make(map[uint64]struct{}, workers)
	for i := 0; i < workers; i++ {
		stamp, err := w.UserStamp(windowUser(i))
		if err != nil {
			t.Fatalf("UserStamp(%q) failed: %v", windowUser(i), err)
		}
		if stamp.Accepted != 1 || stamp.Steps != 1 {
			t.Fatalf("UserStamp(%q) = %+v, want one accepted step", windowUser(i), stamp)
		}
	}
	for i := 0; i < workers; i++ {
		records, err := w.UsedSteps(windowUser(i), 1)
		if err != nil || len(records) != 1 {
			t.Fatalf("UsedSteps(%q) = %d/%v, want one record", windowUser(i), len(records), err)
		}
		sequences[records[0].Sequence] = struct{}{}
	}
	if len(sequences) != workers {
		t.Fatalf("distinct sequences = %d, want %d", len(sequences), workers)
	}
}

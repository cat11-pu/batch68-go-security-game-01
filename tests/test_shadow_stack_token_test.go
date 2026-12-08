package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-sys-13"
)

func shadowConfig() impl.ShadowConfig {
	return impl.ShadowConfig{
		MaxThreads:     8,
		StackSlots:     16,
		MaxTokenGen:    8,
		MaxSwitchDepth: 4,
		MaxSignalDepth: 4,
	}
}

func newShadow() *impl.ShadowStackToken {
	return impl.NewShadowStackToken(shadowConfig())
}

func mustEnable(t *testing.T, s *impl.ShadowStackToken, thread string) {
	t.Helper()
	if err := s.Enable(thread); err != nil {
		t.Fatalf("Enable(%q) failed: %v", thread, err)
	}
}

func mustPush(t *testing.T, s *impl.ShadowStackToken, thread string, addr uint64) impl.ShadowContext {
	t.Helper()
	ctx, err := s.PushCall(thread, addr)
	if err != nil {
		t.Fatalf("PushCall(%q, %#x) failed: %v", thread, addr, err)
	}
	return ctx
}

func TestConfigDefaults(t *testing.T) {
	s := impl.NewShadowStackToken(impl.ShadowConfig{})
	cfg := s.Config()
	if cfg.MaxThreads != 8 || cfg.StackSlots != 16 {
		t.Fatalf("thread/slot limits = %d/%d, want 8/16", cfg.MaxThreads, cfg.StackSlots)
	}
	if cfg.MaxTokenGen != 8 || cfg.MaxSwitchDepth != 4 || cfg.MaxSignalDepth != 4 {
		t.Fatalf("token/switch/signal limits = %d/%d/%d, want 8/4/4", cfg.MaxTokenGen, cfg.MaxSwitchDepth, cfg.MaxSignalDepth)
	}
}

func TestEnableValidation(t *testing.T) {
	s := newShadow()
	if err := s.Enable(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank thread error = %v, want ErrInvalidRequest", err)
	}
	mustEnable(t, s, "t1")
	if err := s.Enable("t1"); !errors.Is(err, impl.ErrAlreadyEnabled) {
		t.Fatalf("second enable error = %v, want ErrAlreadyEnabled", err)
	}
	ctx, ok := s.Thread("t1")
	if !ok || !ctx.Enabled || ctx.ActiveStack != "primary" {
		t.Fatalf("context = %+v/%v, want an enabled primary stack", ctx, ok)
	}
}

func TestThreadBudget(t *testing.T) {
	cfg := shadowConfig()
	cfg.MaxThreads = 1
	s := impl.NewShadowStackToken(cfg)
	mustEnable(t, s, "t1")
	if err := s.Enable("t2"); !errors.Is(err, impl.ErrThreadBudget) {
		t.Fatalf("second thread error = %v, want ErrThreadBudget", err)
	}
	if stats := s.Stats(); stats.Threads != 1 || stats.BudgetRejections != 1 {
		t.Fatalf("stats = %+v, want one thread and one budget rejection", stats)
	}
}

func TestPushPopMatch(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	mustPush(t, s, "t1", 0x1000)
	ctx := mustPush(t, s, "t1", 0x2000)
	if ctx.Depth != 2 {
		t.Fatalf("depth after two calls = %d, want 2", ctx.Depth)
	}
	ctx, err := s.PopReturn("t1", 0x2000)
	if err != nil || ctx.Depth != 1 {
		t.Fatalf("PopReturn = %+v/%v, want the first frame popped", ctx, err)
	}
	ctx, err = s.PopReturn("t1", 0x1000)
	if err != nil || ctx.Depth != 0 {
		t.Fatalf("second PopReturn = %+v/%v, want the stack drained", ctx, err)
	}
	if stats := s.Stats(); stats.Calls != 2 || stats.Returns != 2 {
		t.Fatalf("stats = %+v, want two calls and two returns", stats)
	}
}

func TestPopEmptyStack(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	if _, err := s.PopReturn("t1", 0x1000); !errors.Is(err, impl.ErrStackEmpty) {
		t.Fatalf("empty return error = %v, want ErrStackEmpty", err)
	}
}

func TestStackSlotBudget(t *testing.T) {
	cfg := shadowConfig()
	cfg.StackSlots = 2
	s := impl.NewShadowStackToken(cfg)
	mustEnable(t, s, "t1")
	mustPush(t, s, "t1", 0x1000)
	mustPush(t, s, "t1", 0x2000)
	if _, err := s.PushCall("t1", 0x3000); !errors.Is(err, impl.ErrStackFull) {
		t.Fatalf("third call error = %v, want ErrStackFull", err)
	}
	ctx, ok := s.Thread("t1")
	if !ok || ctx.Depth != 2 {
		t.Fatalf("context = %+v/%v, want two slots kept", ctx, ok)
	}
	if stats := s.Stats(); stats.BudgetRejections != 1 {
		t.Fatalf("budget rejections = %d, want 1", stats.BudgetRejections)
	}
}

func TestReturnMismatchReportsProtection(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	mustPush(t, s, "t1", 0x1000)
	if _, err := s.PopReturn("t1", 0x2000); !errors.Is(err, impl.ErrControlProtection) {
		t.Fatalf("mismatched return error = %v, want ErrControlProtection", err)
	}
	ctx, ok := s.Thread("t1")
	if !ok || ctx.Failures != 1 {
		t.Fatalf("context = %+v/%v, want one recorded failure", ctx, ok)
	}
	if stats := s.Stats(); stats.ControlProtections != 1 {
		t.Fatalf("control protections = %d, want 1", stats.ControlProtections)
	}
}

func TestIssueTokenBinding(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	mustEnable(t, s, "t2")
	token, err := s.IssueToken("t1", "alternate")
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if token.ThreadID != "t1" || token.Target != "alternate" || token.Generation != 1 {
		t.Fatalf("token = %+v, want t1/alternate generation 1", token)
	}
	if _, err := s.IssueToken("ghost", "alternate"); !errors.Is(err, impl.ErrThreadUnknown) {
		t.Fatalf("unknown thread token error = %v, want ErrThreadUnknown", err)
	}
	foreign, err := s.IssueToken("t2", "alternate")
	if err != nil {
		t.Fatalf("IssueToken for t2 failed: %v", err)
	}
	if err := s.InstallToken("t1", foreign); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("foreign token install error = %v, want ErrTokenRejected", err)
	}
	if stats := s.Stats(); stats.TokenIssues != 2 || stats.TokenRejections != 1 {
		t.Fatalf("stats = %+v, want two issued tokens and one rejection", stats)
	}
}

func TestInstallThenSwitch(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	token, err := s.IssueToken("t1", "alternate")
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if err := s.InstallToken("t1", token); err != nil {
		t.Fatalf("InstallToken failed: %v", err)
	}
	if err := s.SwitchStack("t1", token); err != nil {
		t.Fatalf("SwitchStack failed: %v", err)
	}
	ctx, ok := s.Thread("t1")
	if !ok || ctx.ActiveStack != "alternate" || ctx.TokenGeneration != 2 {
		t.Fatalf("context after switch = %+v/%v, want alternate with the next generation", ctx, ok)
	}
	if stats := s.Stats(); stats.Switches != 1 {
		t.Fatalf("switches = %d, want 1", stats.Switches)
	}
}

func TestSwitchWithoutInstallRejected(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	token, err := s.IssueToken("t1", "alternate")
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if err := s.SwitchStack("t1", token); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("uninstalled token switch error = %v, want ErrTokenRejected", err)
	}
	ctx, ok := s.Thread("t1")
	if !ok || ctx.ActiveStack != "primary" {
		t.Fatalf("context after rejected switch = %+v/%v, want primary", ctx, ok)
	}
}

func TestSwitchDepthBudget(t *testing.T) {
	cfg := shadowConfig()
	cfg.MaxSwitchDepth = 1
	s := impl.NewShadowStackToken(cfg)
	mustEnable(t, s, "t1")
	first, err := s.IssueToken("t1", "alternate")
	if err != nil {
		t.Fatalf("first IssueToken failed: %v", err)
	}
	if err := s.InstallToken("t1", first); err != nil {
		t.Fatalf("first InstallToken failed: %v", err)
	}
	if err := s.SwitchStack("t1", first); err != nil {
		t.Fatalf("first switch failed: %v", err)
	}
	second, err := s.IssueToken("t1", "primary")
	if err != nil {
		t.Fatalf("second IssueToken failed: %v", err)
	}
	if err := s.InstallToken("t1", second); err != nil {
		t.Fatalf("second InstallToken failed: %v", err)
	}
	if err := s.SwitchStack("t1", second); !errors.Is(err, impl.ErrSwitchBudget) {
		t.Fatalf("over deep switch error = %v, want ErrSwitchBudget", err)
	}
	ctx, ok := s.Thread("t1")
	if !ok || ctx.ActiveStack != "alternate" {
		t.Fatalf("context after budget rejection = %+v/%v, want alternate kept", ctx, ok)
	}
	if stats := s.Stats(); stats.Switches != 1 || stats.BudgetRejections != 1 {
		t.Fatalf("stats = %+v, want one switch and one budget rejection", stats)
	}
}

func TestTokenGenerationBudget(t *testing.T) {
	cfg := shadowConfig()
	cfg.MaxTokenGen = 2
	s := impl.NewShadowStackToken(cfg)
	mustEnable(t, s, "t1")
	if _, err := s.IssueToken("t1", "alternate"); err != nil {
		t.Fatalf("first token failed: %v", err)
	}
	if _, err := s.IssueToken("t1", "primary"); err != nil {
		t.Fatalf("second token failed: %v", err)
	}
	if _, err := s.IssueToken("t1", "alternate"); !errors.Is(err, impl.ErrTokenBudget) {
		t.Fatalf("third token error = %v, want ErrTokenBudget", err)
	}
	if stats := s.Stats(); stats.TokenIssues != 2 || stats.BudgetRejections != 1 {
		t.Fatalf("stats = %+v, want two tokens and one budget rejection", stats)
	}
}

func TestSignalSavesAndRestores(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	mustPush(t, s, "t1", 0x3000)
	ctx, err := s.Signal("t1", "SIGSEGV")
	if err != nil {
		t.Fatalf("Signal failed: %v", err)
	}
	if ctx.ActiveStack != "alternate" || ctx.Depth != 0 {
		t.Fatalf("context after signal = %+v, want an empty alternate stack", ctx)
	}
	ctx, err = s.SignalReturn("t1", 0x3000)
	if err != nil {
		t.Fatalf("SignalReturn failed: %v", err)
	}
	if ctx.ActiveStack != "primary" || ctx.Depth != 1 {
		t.Fatalf("context after signal return = %+v, want the saved primary frame", ctx)
	}
	if stats := s.Stats(); stats.SignalFrames != 1 {
		t.Fatalf("signal frames = %d, want 1", stats.SignalFrames)
	}
}

func TestSignalReturnRequiresCleanStack(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	if _, err := s.Signal("t1", "SIGBUS"); err != nil {
		t.Fatalf("Signal failed: %v", err)
	}
	mustPush(t, s, "t1", 0x4000)
	mustPush(t, s, "t1", 0x5000)
	if _, err := s.SignalReturn("t1", 0x5000); !errors.Is(err, impl.ErrSignalUnwind) {
		t.Fatalf("unbalanced signal return error = %v, want ErrSignalUnwind", err)
	}
	ctx, ok := s.Thread("t1")
	if !ok || ctx.ActiveStack != "alternate" {
		t.Fatalf("context after failed signal return = %+v/%v, want alternate kept", ctx, ok)
	}
}

func TestSnapshotRestore(t *testing.T) {
	s := newShadow()
	mustEnable(t, s, "t1")
	mustPush(t, s, "t1", 0x1000)
	if _, err := s.IssueToken("t1", "alternate"); err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	target := newShadow()
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	ctx, ok := target.Thread("t1")
	if !ok || ctx.Depth != 1 || ctx.TokenGeneration != 1 || ctx.ActiveStack != "primary" {
		t.Fatalf("restored context = %+v/%v, want the saved depth and token generation", ctx, ok)
	}
	if target.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", target.Stats(), s.Stats())
	}
	before := target.Stats()
	if err := target.Restore([]byte("broken shadow state")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if target.Stats() != before {
		t.Fatalf("stats after failed restore = %+v, want %+v", target.Stats(), before)
	}
}

package task

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	impl "gsb/batch68-go-safety-vuln-08"
)

func sinkConfig() impl.SinkConfig {
	return impl.SinkConfig{MaxPolicies: 8, MaxValueLen: 64, MaxReportRate: 8, Generation: 1, Window: "w1"}
}

func newSink(t *testing.T) *impl.TrustedTypeSink {
	t.Helper()
	s, err := impl.NewTrustedTypeSink(sinkConfig())
	if err != nil {
		t.Fatalf("NewTrustedTypeSink: %v", err)
	}
	return s
}

func htmlPolicy(name string, fallback bool) impl.PolicySpec {
	return impl.PolicySpec{Name: name, Outputs: []string{"html"}, AllowStringFallback: fallback}
}

func mustRegister(t *testing.T, s *impl.TrustedTypeSink, p impl.PolicySpec) {
	t.Helper()
	if err := s.RegisterPolicy(p); err != nil {
		t.Fatalf("RegisterPolicy(%s): %v", p.Name, err)
	}
}

func TestConfigRejectsInvalidLimits(t *testing.T) {
	cfg := sinkConfig()
	cfg.MaxValueLen = 0
	if _, err := impl.NewTrustedTypeSink(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewTrustedTypeSink with zero value length = %v, want ErrInvalidConfig", err)
	}
	cfg = sinkConfig()
	cfg.Generation = -1
	if _, err := impl.NewTrustedTypeSink(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewTrustedTypeSink with a negative generation = %v, want ErrInvalidConfig", err)
	}
}

func TestRegisterPolicyRejectsDuplicate(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	if err := s.RegisterPolicy(htmlPolicy("p1", false)); !errors.Is(err, impl.ErrDuplicatePolicy) {
		t.Fatalf("duplicate RegisterPolicy = %v, want ErrDuplicatePolicy", err)
	}
}

func TestRegisterPolicyRejectsBadType(t *testing.T) {
	s := newSink(t)
	bad := impl.PolicySpec{Name: "p1", Outputs: []string{"bogus"}}
	if err := s.RegisterPolicy(bad); !errors.Is(err, impl.ErrBadType) {
		t.Fatalf("RegisterPolicy with an unknown output type = %v, want ErrBadType", err)
	}
	if policies := s.Policies(); len(policies) != 0 {
		t.Fatalf("Policies = %+v, want a rejected policy to leave the table empty", policies)
	}
}

func TestRegisterPolicyBudget(t *testing.T) {
	cfg := sinkConfig()
	cfg.MaxPolicies = 1
	s, err := impl.NewTrustedTypeSink(cfg)
	if err != nil {
		t.Fatalf("NewTrustedTypeSink: %v", err)
	}
	mustRegister(t, s, htmlPolicy("p1", false))
	if err := s.RegisterPolicy(htmlPolicy("p2", false)); !errors.Is(err, impl.ErrPolicyBudget) {
		t.Fatalf("second RegisterPolicy = %v, want ErrPolicyBudget", err)
	}
	if policies := s.Policies(); len(policies) != 1 {
		t.Fatalf("Policies = %+v, want only the first policy", policies)
	}
}

func TestCreateValueRejectsUnknownPolicy(t *testing.T) {
	s := newSink(t)
	if _, err := s.CreateValue("ghost", "html", "x"); !errors.Is(err, impl.ErrUnknownPolicy) {
		t.Fatalf("CreateValue with an unknown policy = %v, want ErrUnknownPolicy", err)
	}
}

func TestCreateValueRejectsUndeclaredType(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	if _, err := s.CreateValue("p1", "script", "alert(1)"); !errors.Is(err, impl.ErrUnknownType) {
		t.Fatalf("CreateValue with an undeclared type = %v, want ErrUnknownType", err)
	}
}

func TestCreateValueRejectsLongPayload(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	if _, err := s.CreateValue("p1", "html", strings.Repeat("x", 200)); !errors.Is(err, impl.ErrValueTooLong) {
		t.Fatalf("CreateValue with a long payload = %v, want ErrValueTooLong", err)
	}
	if values := s.Values(); len(values) != 0 {
		t.Fatalf("Values = %+v, want no stored value", values)
	}
}

func TestCheckSinkAllowsTrustedValue(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	value, err := s.CreateValue("p1", "html", "<b>ok</b>")
	if err != nil {
		t.Fatalf("CreateValue: %v", err)
	}
	if value.Policy != "p1" || value.Type != "html" || value.Generation != 1 || value.OriginWindow != "w1" {
		t.Fatalf("value = %+v, want the policy, type, generation and window recorded", value)
	}
	verdict, err := s.CheckSink("html", "html", value)
	if err != nil {
		t.Fatalf("CheckSink: %v", err)
	}
	if !verdict.Allowed || verdict.Policy != "p1" {
		t.Fatalf("verdict = %+v, want the trusted value allowed", verdict)
	}
}

func TestCheckSinkBlocksWrongType(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	value, err := s.CreateValue("p1", "html", "<b>ok</b>")
	if err != nil {
		t.Fatalf("CreateValue: %v", err)
	}
	verdict, err := s.CheckSink("script", "script", value)
	if err != nil {
		t.Fatalf("CheckSink: %v", err)
	}
	if verdict.Allowed {
		t.Fatalf("verdict = %+v, want an html value blocked at a script sink", verdict)
	}
	if len(s.Violations()) != 1 || s.Stats().Blocked != 1 {
		t.Fatalf("violations = %+v stats = %+v, want one block reported", s.Violations(), s.Stats())
	}
}

func TestCheckStringBlockedWithoutDefaultPolicy(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	verdict, err := s.CheckString("html", "html", "<b>raw</b>")
	if err != nil {
		t.Fatalf("CheckString: %v", err)
	}
	if verdict.Allowed {
		t.Fatalf("verdict = %+v, want the raw string blocked", verdict)
	}
	if len(s.Violations()) != 1 {
		t.Fatalf("violations = %+v, want the blocked string reported", s.Violations())
	}
}

func TestCheckStringAllowedByDefaultPolicy(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", true))
	if err := s.SetDefaultPolicy("p1"); err != nil {
		t.Fatalf("SetDefaultPolicy: %v", err)
	}
	verdict, err := s.CheckString("html", "html", "<b>ok</b>")
	if err != nil {
		t.Fatalf("CheckString: %v", err)
	}
	if !verdict.Allowed || verdict.Policy != "p1" {
		t.Fatalf("verdict = %+v, want the default policy to create the value", verdict)
	}
	values := s.Values()
	if len(values) != 1 || values[0].Policy != "p1" || values[0].Generation != 1 {
		t.Fatalf("values = %+v, want one implicitly created value from the default policy", values)
	}
}

func TestCheckSinkRejectsUnknownSink(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	value, err := s.CreateValue("p1", "html", "<b>ok</b>")
	if err != nil {
		t.Fatalf("CreateValue: %v", err)
	}
	if _, err := s.CheckSink("iframe", "html", value); !errors.Is(err, impl.ErrUnknownSink) {
		t.Fatalf("CheckSink with an unknown sink = %v, want ErrUnknownSink", err)
	}
	if _, err := s.CheckString("iframe", "html", "x"); !errors.Is(err, impl.ErrUnknownSink) {
		t.Fatalf("CheckString with an unknown sink = %v, want ErrUnknownSink", err)
	}
}

func TestReportRateCapsRecords(t *testing.T) {
	cfg := sinkConfig()
	cfg.MaxReportRate = 1
	s, err := impl.NewTrustedTypeSink(cfg)
	if err != nil {
		t.Fatalf("NewTrustedTypeSink: %v", err)
	}
	mustRegister(t, s, htmlPolicy("p1", false))
	value, err := s.CreateValue("p1", "html", "<b>ok</b>")
	if err != nil {
		t.Fatalf("CreateValue: %v", err)
	}
	for i := 0; i < 2; i++ {
		verdict, err := s.CheckSink("script", "script", value)
		if err != nil {
			t.Fatalf("CheckSink: %v", err)
		}
		if verdict.Allowed {
			t.Fatalf("verdict = %+v, want a block even after the report cap", verdict)
		}
	}
	stats := s.Stats()
	if stats.Blocked != 2 || stats.Reported != 1 || stats.Dropped != 1 {
		t.Fatalf("stats = %+v, want two blocks with one report and one drop", stats)
	}
	if len(s.Violations()) != 1 {
		t.Fatalf("violations = %+v, want only the first record kept", s.Violations())
	}
}

func TestSnapshotRestoreKeepsPolicyTable(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	if _, err := s.CreateValue("p1", "html", "<b>ok</b>"); err != nil {
		t.Fatalf("CreateValue: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	other := newSink(t)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !reflect.DeepEqual(s.Policies(), other.Policies()) {
		t.Fatalf("Policies after restore = %+v, want %+v", other.Policies(), s.Policies())
	}
	if !reflect.DeepEqual(s.Values(), other.Values()) {
		t.Fatalf("Values after restore = %+v, want %+v", other.Values(), s.Values())
	}
	if !reflect.DeepEqual(s.Stats(), other.Stats()) {
		t.Fatalf("Stats after restore = %+v, want %+v", other.Stats(), s.Stats())
	}
}

func TestRestoreRejectsGenerationMismatch(t *testing.T) {
	s := newSink(t)
	mustRegister(t, s, htmlPolicy("p1", false))
	if _, err := s.CreateValue("p1", "html", "<b>ok</b>"); err != nil {
		t.Fatalf("CreateValue: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	cfg := sinkConfig()
	cfg.Generation = 2
	other, err := impl.NewTrustedTypeSink(cfg)
	if err != nil {
		t.Fatalf("NewTrustedTypeSink: %v", err)
	}
	if err := other.Restore(data); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("Restore under a newer generation = %v, want ErrGenerationMismatch", err)
	}
}

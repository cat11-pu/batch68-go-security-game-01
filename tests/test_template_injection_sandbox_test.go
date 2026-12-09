package task

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-vuln-03"
)

func newSandbox(cfg impl.SandboxConfig) *impl.TemplateInjectionSandbox {
	return impl.NewTemplateInjectionSandbox(cfg)
}

func strValue(s string) impl.Value {
	return impl.Value{Kind: impl.ValueString, Str: s}
}

func listValue(items ...string) impl.Value {
	values := make([]impl.Value, 0, len(items))
	for _, item := range items {
		values = append(values, strValue(item))
	}
	return impl.Value{Kind: impl.ValueList, List: values}
}

func TestEmptyInputAndDefaultBounds(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{})
	cfg := g.Config()
	if cfg.MaxTemplateBytes != impl.DefaultMaxTemplateBytes || cfg.MaxDepth != impl.DefaultMaxDepth {
		t.Fatalf("normalized byte/depth bounds = %d/%d, want %d/%d",
			cfg.MaxTemplateBytes, cfg.MaxDepth,
			impl.DefaultMaxTemplateBytes, impl.DefaultMaxDepth)
	}
	if cfg.MaxNodes != impl.DefaultMaxNodes || cfg.MaxOutputBytes != impl.DefaultMaxOutputBytes {
		t.Fatalf("normalized node/output bounds = %d/%d, want %d/%d",
			cfg.MaxNodes, cfg.MaxOutputBytes,
			impl.DefaultMaxNodes, impl.DefaultMaxOutputBytes)
	}
	if cfg.Timeout != impl.DefaultTimeout {
		t.Fatalf("normalized timeout = %v, want %v", cfg.Timeout, impl.DefaultTimeout)
	}
	for _, source := range []string{"", "  \t ", "{{}}"} {
		if _, err := g.Compile(source); !errors.Is(err, impl.ErrBadTemplate) {
			t.Fatalf("Compile(%q) error = %v, want ErrBadTemplate", source, err)
		}
	}
	if out, err := g.Escape("", "html"); err != nil || out != "" {
		t.Fatalf("Escape(empty) = %q/%v, want an empty successful result", out, err)
	}
}

func TestDuplicateCapabilitiesAndRepeatedPlaceholders(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{
		Capabilities: []string{"upper", " UPPER ", "lower", "upper", " lower"},
	})
	caps := g.Capabilities()
	if len(caps) != 2 || caps[0] != "upper" || caps[1] != "lower" {
		t.Fatalf("capabilities = %v, want [upper lower]", caps)
	}
	source := "{{ upper .Name }}:{{ upper .Name }}:{{ lower .Name }}"
	out, err := g.Render(context.Background(), source, map[string]impl.Value{"Name": strValue("Go")})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if out != "GO:GO:go" {
		t.Fatalf("output = %q, want %q", out, "GO:GO:go")
	}
	if stats := g.Stats(); stats.Evaluations != 1 || stats.Succeeded != 1 {
		t.Fatalf("stats = %+v, want one successful evaluation", stats)
	}
}

func TestInputBoundaryAndOutOfRangeAccess(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{MaxTemplateBytes: 32})
	oversized := strings.Repeat("a", 33)
	if _, err := g.Compile(oversized); !errors.Is(err, impl.ErrInputTooLarge) {
		t.Fatalf("oversized Compile error = %v, want ErrInputTooLarge", err)
	}
	exact := strings.Repeat("a", 32)
	if _, err := g.Compile(exact); err != nil {
		t.Fatalf("boundary Compile failed: %v", err)
	}
	indexed, err := g.Compile("{{ .Items[5] }}")
	if err != nil {
		t.Fatalf("Compile indexed template failed: %v", err)
	}
	if _, err := g.Evaluate(context.Background(), indexed, map[string]impl.Value{
		"Items": listValue("a", "b"),
	}); !errors.Is(err, impl.ErrOutOfRange) {
		t.Fatalf("index error = %v, want ErrOutOfRange", err)
	}
	empty, err := g.Compile("{{ .Missing }}")
	if err != nil {
		t.Fatalf("Compile empty-data template failed: %v", err)
	}
	if _, err := g.Evaluate(context.Background(), empty, map[string]impl.Value{}); !errors.Is(err, impl.ErrUnknownValue) {
		t.Fatalf("empty data error = %v, want ErrUnknownValue", err)
	}
}

func TestInjectionPayloadsRejected(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{})
	payloads := []string{
		`{{ .Name | exec }}`,
		`{{ template "layout" . }}`,
		`{{ .__class__.__mro__ }}`,
		`{{ printf "%s" .Name }}`,
		`{{ .Name }}{{ .Name }}{{ include "secret" }}`,
	}
	for _, payload := range payloads {
		_, err := g.Compile(payload)
		if err == nil {
			t.Fatalf("Compile(%q) succeeded, want a rejection", payload)
		}
		if !errors.Is(err, impl.ErrBadTemplate) &&
			!errors.Is(err, impl.ErrBadExpression) &&
			!errors.Is(err, impl.ErrEscapeAttempt) &&
			!errors.Is(err, impl.ErrCapabilityDenied) {
			t.Fatalf("Compile(%q) error = %v, want a template/escape/capability rejection", payload, err)
		}
	}
	out, err := g.Render(context.Background(), "{{ .Bio }}", map[string]impl.Value{
		"Bio": strValue(`<script>alert("x")</script>`),
	})
	if err != nil {
		t.Fatalf("Render benign template failed: %v", err)
	}
	if strings.Contains(out, "<script>") {
		t.Fatalf("output = %q, want the markup escaped", out)
	}
}

func TestReflectionPathEscapeBlocked(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{})
	payloads := []string{
		`{{ reflect.ValueOf .Name }}`,
		`{{ .Name.GetType }}`,
		`{{ .Name.__class__ }}`,
		`{{ .Items.class.forName }}`,
		`{{ $.Runtime.GetMethod "exec" }}`,
	}
	for _, payload := range payloads {
		if _, err := g.Compile(payload); !errors.Is(err, impl.ErrEscapeAttempt) {
			t.Fatalf("Compile(%q) error = %v, want ErrEscapeAttempt", payload, err)
		}
	}
	if stats := g.Stats(); stats.EscapeBlocked != len(payloads) {
		t.Fatalf("escape blocked = %d, want %d", stats.EscapeBlocked, len(payloads))
	}
}

func TestMethodCallEscapeBlocked(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{})
	payloads := []string{
		`{{ .Name.Method() }}`,
		`{{ (index .Items 0).Call }}`,
		`{{ .Name["M"]() }}`,
		`{{ upper .Name | lower | .Exec }}`,
	}
	for _, payload := range payloads {
		_, err := g.Compile(payload)
		if !errors.Is(err, impl.ErrEscapeAttempt) && !errors.Is(err, impl.ErrBadExpression) {
			t.Fatalf("Compile(%q) error = %v, want an escape or grammar rejection", payload, err)
		}
	}
	if err := g.AllowCapability("os/exec"); !errors.Is(err, impl.ErrCapabilityDenied) {
		t.Fatalf("unsafe capability registration error = %v, want ErrCapabilityDenied", err)
	}
}

func TestCapabilityWhitelistEnforced(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{})
	data := map[string]impl.Value{"Items": listValue("a", "b")}
	if _, err := g.Render(context.Background(), "{{ join .Items }}", data); !errors.Is(err, impl.ErrCapabilityDenied) {
		t.Fatalf("unknown capability error = %v, want ErrCapabilityDenied", err)
	}
	if err := g.AllowCapability("join"); err != nil {
		t.Fatalf("AllowCapability(join) failed: %v", err)
	}
	out, err := g.Render(context.Background(), "{{ join .Items }}", data)
	if err != nil {
		t.Fatalf("allowed capability render failed: %v", err)
	}
	if out != "a,b" {
		t.Fatalf("join output = %q, want %q", out, "a,b")
	}
	if err := g.AllowCapability("os/exec"); !errors.Is(err, impl.ErrCapabilityDenied) {
		t.Fatalf("unsafe capability error = %v, want ErrCapabilityDenied", err)
	}
	if stats := g.Stats(); stats.CapabilityDenied < 2 {
		t.Fatalf("capability denials = %d, want at least 2", stats.CapabilityDenied)
	}
}

func TestDepthBudgetExhausted(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{MaxDepth: 3})
	deep := "{{ upper (lower (trim (upper .Name))) }}"
	if _, err := g.Compile(deep); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("deep expression error = %v, want ErrDepthBudget", err)
	}
	within, err := g.Compile("{{ upper (lower .Name) }}")
	if err != nil {
		t.Fatalf("Compile within-depth expression failed: %v", err)
	}
	if _, err := g.Evaluate(context.Background(), within, map[string]impl.Value{
		"Name": strValue(" Go "),
	}); err != nil {
		t.Fatalf("Evaluate within depth failed: %v", err)
	}
	if stats := g.Stats(); stats.BudgetExhausted != 1 {
		t.Fatalf("budget exhausted = %d, want 1", stats.BudgetExhausted)
	}
}

func TestNodeBudgetExhausted(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{MaxNodes: 6})
	var repeated strings.Builder
	for i := 0; i < 10; i++ {
		repeated.WriteString("{{ .A }}")
	}
	if _, err := g.Compile(repeated.String()); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("many placeholders error = %v, want ErrNodeBudget", err)
	}
	piped := "{{ .A | upper | lower | trim | upper | lower | trim }}"
	if _, err := g.Compile(piped); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("long pipe error = %v, want ErrNodeBudget", err)
	}
	if stats := g.Stats(); stats.BudgetExhausted < 2 {
		t.Fatalf("budget exhausted = %d, want at least 2", stats.BudgetExhausted)
	}
}

func TestOutputBudgetAfterEscaping(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{MaxOutputBytes: 16})
	if _, err := g.Render(context.Background(), strings.Repeat("x", 17), nil); !errors.Is(err, impl.ErrOutputBudget) {
		t.Fatalf("literal output error = %v, want ErrOutputBudget", err)
	}
	markup := `"'&<>`
	if _, err := g.Render(context.Background(), "{{ .Markup }}", map[string]impl.Value{
		"Markup": strValue(markup),
	}); !errors.Is(err, impl.ErrOutputBudget) {
		t.Fatalf("escaped output error = %v, want ErrOutputBudget", err)
	}
	if stats := g.Stats(); stats.BudgetExhausted < 2 {
		t.Fatalf("budget exhausted = %d, want at least 2", stats.BudgetExhausted)
	}
}

func TestDeadlineMapsToTimeout(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{Timeout: 5 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	if _, err := g.Render(ctx, "{{ upper .Name }}", map[string]impl.Value{
		"Name": strValue("go"),
	}); !errors.Is(err, impl.ErrTimeout) {
		t.Fatalf("deadline error = %v, want ErrTimeout", err)
	}
	if stats := g.Stats(); stats.Timeouts != 1 || stats.Succeeded != 0 {
		t.Fatalf("stats = %+v, want one timeout and no success", stats)
	}
}

func TestCancellationStopsEvaluation(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := g.Render(ctx, "{{ upper .Name }}", map[string]impl.Value{
		"Name": strValue("go"),
	}); !errors.Is(err, impl.ErrCanceled) {
		t.Fatalf("canceled error = %v, want ErrCanceled", err)
	}
	if stats := g.Stats(); stats.Canceled != 1 || stats.Timeouts != 0 {
		t.Fatalf("stats = %+v, want one cancellation and no timeout", stats)
	}
	out, err := g.Render(context.Background(), "{{ upper .Name }}", map[string]impl.Value{
		"Name": strValue("go"),
	})
	if err != nil || out != "GO" {
		t.Fatalf("post-cancel render = %q/%v, want GO success", out, err)
	}
}

func TestConcurrentEvaluationIsolation(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{MaxNodes: 64})
	const workers = 12
	const rounds = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			name := fmt.Sprintf("w%02d", id)
			want := strings.ToUpper(name) + "/" + name
			for i := 0; i < rounds; i++ {
				out, err := g.Render(context.Background(), "{{ upper .Name }}/{{ .Name }}", map[string]impl.Value{
					"Name": strValue(name),
				})
				if err != nil {
					errs <- fmt.Errorf("worker %d render: %w", id, err)
					return
				}
				if out != want {
					errs <- fmt.Errorf("worker %d output = %q, want %q", id, out, want)
					return
				}
				_ = g.Stats()
			}
		}(worker)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent evaluation failed: %v", err)
	}
	if stats := g.Stats(); stats.Succeeded != workers*rounds {
		t.Fatalf("succeeded = %d, want %d", stats.Succeeded, workers*rounds)
	}
}

func TestSnapshotRestoreRoundTrip(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{MaxTemplateBytes: 128})
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if _, err := g.Render(ctx, "{{ upper .Name }}", map[string]impl.Value{
			"Name": strValue("go"),
		}); err != nil {
			t.Fatalf("Render %d failed: %v", i, err)
		}
	}
	if _, err := g.Render(ctx, "{{ nope .Name }}", map[string]impl.Value{
		"Name": strValue("go"),
	}); !errors.Is(err, impl.ErrCapabilityDenied) {
		t.Fatalf("denied render error = %v, want ErrCapabilityDenied", err)
	}
	data, err := g.Snapshot()
	if err != nil || len(data) == 0 {
		t.Fatalf("Snapshot = %d bytes/%v, want a non-empty payload", len(data), err)
	}
	restored := newSandbox(impl.SandboxConfig{MaxTemplateBytes: 128})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := restored.Stats(), g.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	if len(restored.Traces()) != len(g.Traces()) {
		t.Fatalf("restored traces = %d, want %d", len(restored.Traces()), len(g.Traces()))
	}
	if err := restored.Restore([]byte("{broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got, want := restored.Stats(), g.Stats(); got != want {
		t.Fatalf("stats after failed restore = %+v, want %+v", got, want)
	}
}

func TestStatsTracesAndRepeatedEvaluation(t *testing.T) {
	g := newSandbox(impl.SandboxConfig{MaxNodes: 32, MaxDepth: 4})
	ctx := context.Background()
	var last string
	for i := 0; i < 5; i++ {
		out, err := g.Render(ctx, "{{ upper .A }}::{{ lower .B }}::{{ upper .A }}", map[string]impl.Value{
			"A": strValue("Go"),
			"B": strValue("SAFE"),
		})
		if err != nil {
			t.Fatalf("Render %d failed: %v", i, err)
		}
		if i > 0 && out != last {
			t.Fatalf("output changed between identical runs: %q then %q", last, out)
		}
		last = out
	}
	if last != "GO::safe::GO" {
		t.Fatalf("output = %q, want %q", last, "GO::safe::GO")
	}
	stats := g.Stats()
	if stats.Evaluations != 5 || stats.Succeeded != 5 {
		t.Fatalf("evaluations/succeeded = %d/%d, want 5/5", stats.Evaluations, stats.Succeeded)
	}
	if stats.NodesVisited == 0 || stats.OutputBytes != len(last)*5 {
		t.Fatalf("nodes/output bytes = %d/%d, want positive nodes and %d bytes",
			stats.NodesVisited, stats.OutputBytes, len(last)*5)
	}
	if stats.MaxDepthSeen > 4 {
		t.Fatalf("max depth seen = %d, want at most 4", stats.MaxDepthSeen)
	}
	traces := g.Traces()
	if len(traces) != 5 {
		t.Fatalf("traces = %d, want 5", len(traces))
	}
	for i, trace := range traces {
		if trace.Seq != i+1 || trace.State != impl.StateSucceeded || trace.Nodes == 0 {
			t.Fatalf("trace %d = %+v, want a successful sequenced record", i, trace)
		}
	}
}

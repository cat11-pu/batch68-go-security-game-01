package task

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	impl "gsb/batch68-go-safety-vuln-03"
)

func acceptanceData() map[string]impl.Value {
	return map[string]impl.Value{
		"Name":   strValue("Go"),
		"Markup": strValue(`"'&<>`),
		"Path":   strValue("/a b?x=1&y=2"),
		"Items":  listValue("a", "b"),
	}
}

func isTemplateRejection(err error) bool {
	return errors.Is(err, impl.ErrBadTemplate) ||
		errors.Is(err, impl.ErrBadExpression) ||
		errors.Is(err, impl.ErrEscapeAttempt) ||
		errors.Is(err, impl.ErrCapabilityDenied)
}

func TestTemplateAcceptanceAttackMatrix(t *testing.T) {
	sandbox := newSandbox(impl.SandboxConfig{})
	attacks := []struct {
		name   string
		source string
		want   error
		reason string
	}{
		{"dunder-class", `{{ .Name.__class__ }}`, impl.ErrEscapeAttempt, "__class__"},
		{"dunder-mro", `{{ .Name.__mro__ }}`, impl.ErrEscapeAttempt, "__mro__"},
		{"dunder-mro-chain", `{{ .Name.__mro__.__class__ }}`, impl.ErrEscapeAttempt, "__class__"},
		{"java-class-for-name", `{{ .Items.class.forName }}`, impl.ErrEscapeAttempt, "forName"},
		{"reflect-qualified-call", `{{ reflect.ValueOf .Name }}`, impl.ErrEscapeAttempt, "reflect"},
		{"uppercase-reflect", `{{ REFLECT.ValueOf .Name }}`, impl.ErrEscapeAttempt, "ValueOf"},
		{"root-runtime-method", `{{ $.Runtime.GetMethod "exec" }}`, impl.ErrEscapeAttempt, "GetMethod"},
		{"get-type", `{{ .Name.GetType }}`, impl.ErrEscapeAttempt, "GetType"},
		{"explicit-method-call", `{{ .Name.Method() }}`, impl.ErrEscapeAttempt, "method"},
		{"parenthesized-index-call", `{{ (index .Items 0).Call }}`, impl.ErrEscapeAttempt, "Call"},
		{"bracket-index-call", `{{ .Name["M"]() }}`, impl.ErrEscapeAttempt, "method"},
		{"pipe-property-method", `{{ upper .Name | lower | .Exec }}`, impl.ErrEscapeAttempt, "Exec"},
		{"pipe-exec", `{{ .Name | exec }}`, impl.ErrEscapeAttempt, "exec"},
		{"pipe-uppercase-exec", `{{ .Name | EXEC }}`, impl.ErrEscapeAttempt, "exec"},
		{"exec-call", `{{ exec .Name }}`, impl.ErrEscapeAttempt, "exec"},
		{"eval-call", `{{ eval .Name }}`, impl.ErrEscapeAttempt, "eval"},
		{"template-builtin", `{{ template "layout" . }}`, impl.ErrEscapeAttempt, "template"},
		{"include-builtin", `{{ include "secret" }}`, impl.ErrEscapeAttempt, "include"},
		{"printf-builtin", `{{ printf "%s" .Name }}`, impl.ErrEscapeAttempt, "printf"},
		{"dangerous-index-key", `{{ .Items["__class__"] }}`, impl.ErrEscapeAttempt, "__class__"},
		{"pipe-method-name", `{{ .Name | method }}`, impl.ErrEscapeAttempt, "method"},
		{"unknown-join", `{{ join .Items }}`, impl.ErrCapabilityDenied, "join"},
		{"unknown-custom-capability", `{{ custom_cap .Name }}`, impl.ErrCapabilityDenied, "custom_cap"},
		{"slash-capability", `{{ os/exec }}`, impl.ErrBadExpression, "unexpected"},
		{"unclosed-action", `{{ .Name`, impl.ErrBadTemplate, "unclosed"},
		{"empty-action", `{{}}`, impl.ErrBadTemplate, "empty"},
		{"broken-index", `{{ .Name[ }}`, impl.ErrBadExpression, "expected"},
		{"double-dot-path", `{{ .Name..Method }}`, impl.ErrBadExpression, "expected"},
	}

	for _, attack := range attacks {
		t.Run(attack.name, func(t *testing.T) {
			_, compileErr := sandbox.Compile(attack.source)
			if compileErr == nil {
				t.Fatalf("Compile(%q) succeeded; want %v", attack.source, attack.want)
			}
			if !errors.Is(compileErr, attack.want) {
				t.Fatalf("Compile(%q) error = %v; want errors.Is %v", attack.source, compileErr, attack.want)
			}
			if attack.reason != "" && !strings.Contains(strings.ToLower(compileErr.Error()), strings.ToLower(attack.reason)) {
				t.Fatalf("reason %q does not identify trigger %q: %v", compileErr.Error(), attack.reason, compileErr)
			}

			output, renderErr := sandbox.Render(context.Background(), attack.source, acceptanceData())
			if renderErr == nil {
				t.Fatalf("Render(%q) returned output %q; want rejection", attack.source, output)
			}
			if output != "" {
				t.Fatalf("Render(%q) returned partial output %q after rejection", attack.source, output)
			}
			if !errors.Is(renderErr, attack.want) {
				t.Fatalf("Render(%q) error = %v; want %v", attack.source, renderErr, attack.want)
			}
		})
	}
}

func TestTemplateAcceptanceAttackSamplingRepeated(t *testing.T) {
	sandbox := newSandbox(impl.SandboxConfig{})
	payloads := []string{
		`{{ .Name.__class__.__mro__ }}`,
		`{{ reflect.ValueOf .Name }}`,
		`{{ $.Runtime.GetMethod "exec" }}`,
		`{{ .Name.Method() }}`,
		`{{ .Name["M"]() }}`,
		`{{ .Name | exec }}`,
		`{{ template "layout" . }}`,
		`{{ include "secret" }}`,
		`{{ printf "%s" .Name }}`,
		`{{ join .Items }}`,
	}
	const repeats = 50
	rejected := 0
	for _, payload := range payloads {
		for round := 0; round < repeats; round++ {
			output, err := sandbox.Render(context.Background(), payload, acceptanceData())
			if err == nil || output != "" {
				t.Fatalf("payload %q round %d produced output=%q err=%v", payload, round, output, err)
			}
			if !isTemplateRejection(err) {
				t.Fatalf("payload %q round %d got non-distinguishable error %v", payload, round, err)
			}
			rejected++
		}
	}
	if rejected != len(payloads)*repeats {
		t.Fatalf("rejected=%d, want %d", rejected, len(payloads)*repeats)
	}
	stats := sandbox.Stats()
	if stats.EscapeBlocked+stats.CapabilityDenied == 0 {
		t.Fatalf("rejection counters not populated: %+v", stats)
	}
	t.Logf("attack sampling rejected=%d escape=%d capability=%d", rejected, stats.EscapeBlocked, stats.CapabilityDenied)
}

func TestTemplateAcceptanceEscapeContextsAndReasons(t *testing.T) {
	sandbox := newSandbox(impl.SandboxConfig{})
	dangerous := `"'&<>`
	contextCases := []struct {
		context string
		want    string
	}{
		{"html", `&#34;&#39;&amp;&lt;&gt;`},
		{"HTML", `&#34;&#39;&amp;&lt;&gt;`},
		{"attr", `&#34;&#39;&amp;&lt;&gt;`},
		{"js", `\"\'\u0026\u003c\u003e`},
		{"javascript", `\"\'\u0026\u003c\u003e`},
		{"url", `%22%27%26%3C%3E`},
		{"text", dangerous},
	}
	for _, tc := range contextCases {
		got, err := sandbox.Escape(dangerous, tc.context)
		if err != nil {
			t.Fatalf("Escape(%q) error: %v", tc.context, err)
		}
		if got != tc.want {
			t.Fatalf("Escape(%q) = %q, want %q", tc.context, got, tc.want)
		}
	}
	if _, err := sandbox.Escape(dangerous, "markdown"); !errors.Is(err, impl.ErrBadContext) {
		t.Fatalf("unknown context error = %v, want ErrBadContext", err)
	}

	data := acceptanceData()
	templateCases := []struct {
		source string
		want   string
	}{
		{`{{ .Markup }}`, `&#34;&#39;&amp;&lt;&gt;`},
		{`{{ html .Markup }}`, `&#34;&#39;&amp;&lt;&gt;`},
		{`{{ attr .Markup }}`, `&#34;&#39;&amp;&lt;&gt;`},
		{`{{ js .Markup }}`, `\"\'\u0026\u003c\u003e`},
		{`{{ url .Markup }}`, `%22%27%26%3C%3E`},
		{`{{ text .Markup }}`, dangerous},
		{`{{ .Markup | html }}`, `&#34;&#39;&amp;&lt;&gt;`},
		{`{{ .Markup | attr }}`, `&#34;&#39;&amp;&lt;&gt;`},
		{`{{ .Markup | js }}`, `\"\'\u0026\u003c\u003e`},
		{`{{ .Markup | url }}`, `%22%27%26%3C%3E`},
	}
	for _, tc := range templateCases {
		output, err := sandbox.Render(context.Background(), tc.source, data)
		if err != nil {
			t.Fatalf("Render(%q) error: %v", tc.source, err)
		}
		if output != tc.want {
			t.Fatalf("Render(%q) = %q, want %q", tc.source, output, tc.want)
		}
	}

	_, err := sandbox.Render(context.Background(), `{{ .Name.__class__ }}`, data)
	if !errors.Is(err, impl.ErrEscapeAttempt) {
		t.Fatalf("causal render error = %v, want ErrEscapeAttempt", err)
	}
	traces := sandbox.Traces()
	last := traces[len(traces)-1]
	if last.State != impl.StateRejected || last.Reason != err.Error() {
		t.Fatalf("last trace = %+v; want rejected reason %q", last, err.Error())
	}
	if !strings.Contains(last.Reason, "__class__") {
		t.Fatalf("trace reason %q does not name real trigger", last.Reason)
	}
}

func TestTemplateAcceptanceThresholdBoundariesInOneChain(t *testing.T) {
	sandbox := newSandbox(impl.SandboxConfig{})
	cfg := sandbox.Config()
	if cfg.MaxDepth != impl.DefaultMaxDepth || cfg.MaxNodes != impl.DefaultMaxNodes || cfg.MaxOutputBytes != impl.DefaultMaxOutputBytes {
		t.Fatalf("default thresholds = %+v", cfg)
	}

	depthExpression := ".Value"
	for depth := 0; depth < impl.DefaultMaxDepth; depth++ {
		depthExpression = fmt.Sprintf("upper (%s)", depthExpression)
	}
	depthSource := "{{ " + depthExpression + " }}"
	compiledDepth, err := sandbox.Compile(depthSource)
	if err != nil {
		t.Fatalf("depth=8 Compile failed: %v", err)
	}
	if compiledDepth.Depth != impl.DefaultMaxDepth {
		t.Fatalf("compiled depth = %d, want 8", compiledDepth.Depth)
	}
	depthResult, err := sandbox.Evaluate(context.Background(), compiledDepth, map[string]impl.Value{
		"Value": strValue("boundary"),
	})
	if err != nil {
		t.Fatalf("depth=8 Evaluate failed: %v", err)
	}
	if depthResult.Depth != 8 || depthResult.Nodes != 9 || depthResult.Output != "BOUNDARY" {
		t.Fatalf("depth boundary result = %+v output=%q", depthResult, depthResult.Output)
	}

	depthTooDeep := ".Value"
	for depth := 0; depth < impl.DefaultMaxDepth+1; depth++ {
		depthTooDeep = fmt.Sprintf("upper (%s)", depthTooDeep)
	}
	if _, err := sandbox.Compile("{{ " + depthTooDeep + " }}"); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("depth=9 error = %v, want ErrDepthBudget", err)
	}

	nodeBoundary := strings.Repeat("{{.A}}", impl.DefaultMaxNodes)
	if len(nodeBoundary) != impl.DefaultMaxNodes*len("{{.A}}") {
		t.Fatalf("node boundary source length = %d", len(nodeBoundary))
	}
	nodeTemplate, err := sandbox.Compile(nodeBoundary)
	if err != nil {
		t.Fatalf("nodes=256 Compile failed: %v", err)
	}
	nodeResult, err := sandbox.Evaluate(context.Background(), nodeTemplate, map[string]impl.Value{"A": strValue("x")})
	if err != nil {
		t.Fatalf("nodes=256 Evaluate failed: %v", err)
	}
	if nodeResult.Nodes != impl.DefaultMaxNodes || len(nodeResult.Output) != impl.DefaultMaxNodes {
		t.Fatalf("node boundary result nodes/output = %d/%d", nodeResult.Nodes, len(nodeResult.Output))
	}
	nodeOverflow := strings.Repeat("{{.A}}", impl.DefaultMaxNodes+1)
	if _, err := sandbox.Compile(nodeOverflow); !errors.Is(err, impl.ErrNodeBudget) {
		t.Fatalf("nodes=257 error = %v, want ErrNodeBudget", err)
	}

	spacedBoundary := strings.Repeat("{{ .A }}", impl.DefaultMaxNodes)
	if len(spacedBoundary) != impl.DefaultMaxTemplateBytes {
		t.Fatalf("spaced 256-placeholder source length = %d, want %d", len(spacedBoundary), impl.DefaultMaxTemplateBytes)
	}
	spacedTemplate, err := sandbox.Compile(spacedBoundary)
	if err != nil {
		t.Fatalf("spaced nodes=256 and input=2048 Compile failed: %v", err)
	}
	if spacedTemplate.Nodes != impl.DefaultMaxNodes {
		t.Fatalf("spaced template nodes = %d, want 256", spacedTemplate.Nodes)
	}
	spacedResult, err := sandbox.Evaluate(context.Background(), spacedTemplate, map[string]impl.Value{"A": strValue("x")})
	if err != nil {
		t.Fatalf("spaced boundary Evaluate failed: %v", err)
	}
	if spacedResult.Nodes != 256 || len(spacedResult.Output) != 256 {
		t.Fatalf("spaced boundary result nodes/output = %d/%d", spacedResult.Nodes, len(spacedResult.Output))
	}

	outputBoundary, err := sandbox.Render(context.Background(), "{{ .A }}", map[string]impl.Value{
		"A": strValue(strings.Repeat("x", impl.DefaultMaxOutputBytes)),
	})
	if err != nil {
		t.Fatalf("output=4096 Render failed: %v", err)
	}
	if len(outputBoundary) != impl.DefaultMaxOutputBytes {
		t.Fatalf("output length = %d, want 4096", len(outputBoundary))
	}
	if _, err := sandbox.Render(context.Background(), "{{ .A }}", map[string]impl.Value{
		"A": strValue(strings.Repeat("x", impl.DefaultMaxOutputBytes+1)),
	}); !errors.Is(err, impl.ErrOutputBudget) {
		t.Fatalf("output=4097 error = %v, want ErrOutputBudget", err)
	}

	combinedSource := strings.Repeat("{{.A}}", impl.DefaultMaxNodes)
	combinedTemplate, err := sandbox.Compile(combinedSource)
	if err != nil {
		t.Fatalf("combined boundary Compile failed: %v", err)
	}
	combinedResult, err := sandbox.Evaluate(context.Background(), combinedTemplate, map[string]impl.Value{
		"A": strValue(strings.Repeat("x", 16)),
	})
	if err != nil {
		t.Fatalf("combined node/output boundary failed: %v", err)
	}
	if combinedResult.Nodes != 256 || len(combinedResult.Output) != 4096 {
		t.Fatalf("combined boundary = nodes %d output %d", combinedResult.Nodes, len(combinedResult.Output))
	}
}

func TestTemplateAcceptanceBudgetFailuresAreDistinguishable(t *testing.T) {
	cases := []struct {
		name    string
		cfg     impl.SandboxConfig
		source  string
		data    map[string]impl.Value
		wantErr error
	}{
		{
			name:    "depth",
			cfg:     impl.SandboxConfig{MaxDepth: 3},
			source:  `{{ upper (lower (trim (upper .Name))) }}`,
			data:    map[string]impl.Value{"Name": strValue("go")},
			wantErr: impl.ErrDepthBudget,
		},
		{
			name:    "nodes",
			cfg:     impl.SandboxConfig{MaxNodes: 6},
			source:  strings.Repeat("{{ .A }}", 10),
			data:    map[string]impl.Value{"A": strValue("x")},
			wantErr: impl.ErrNodeBudget,
		},
		{
			name:    "output",
			cfg:     impl.SandboxConfig{MaxOutputBytes: 16},
			source:  strings.Repeat("x", 17),
			data:    nil,
			wantErr: impl.ErrOutputBudget,
		},
		{
			name:    "escaped-output",
			cfg:     impl.SandboxConfig{MaxOutputBytes: 16},
			source:  `{{ .Markup }}`,
			data:    map[string]impl.Value{"Markup": strValue(`"'&<>`)},
			wantErr: impl.ErrOutputBudget,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sandbox := newSandbox(tc.cfg)
			output, err := sandbox.Render(context.Background(), tc.source, tc.data)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("Render error = %v, want %v", err, tc.wantErr)
			}
			if output != "" {
				t.Fatalf("failure returned output %q", output)
			}
			stats := sandbox.Stats()
			if stats.BudgetExhausted != 1 || stats.Succeeded != 0 {
				t.Fatalf("stats = %+v; want one budget rejection and no success", stats)
			}
			traces := sandbox.Traces()
			if len(traces) != 1 || traces[0].State != impl.StateRejected || !strings.Contains(traces[0].Reason, tc.wantErr.Error()) {
				t.Fatalf("trace = %+v", traces)
			}
		})
	}
}

type concurrentEvalReport struct {
	worker   int
	nodes    int
	calls    int
	outBytes int
	output   string
}

func TestTemplateAcceptanceConcurrentSameTemplateSampling(t *testing.T) {
	sandbox := newSandbox(impl.SandboxConfig{MaxNodes: 64})
	source := `{{ upper .Name }}/{{ .Name }}`
	compiled, err := sandbox.Compile(source)
	if err != nil {
		t.Fatalf("Compile shared template: %v", err)
	}

	const workers = 32
	const rounds = 50
	totalCalls := workers * rounds
	reports := make(chan concurrentEvalReport, totalCalls)
	errs := make(chan error, workers)
	var workersWG sync.WaitGroup

	samplingDone := make(chan struct{})
	var samplerWG sync.WaitGroup
	samplerWG.Add(1)
	go func() {
		defer samplerWG.Done()
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-samplingDone:
				return
			case <-ticker.C:
				_ = sandbox.Stats()
				_ = sandbox.Traces()
			}
		}
	}()

	for worker := 0; worker < workers; worker++ {
		workersWG.Add(1)
		go func(id int) {
			defer workersWG.Done()
			name := fmt.Sprintf("w%02d", id)
			want := strings.ToUpper(name) + "/" + name
			for round := 0; round < rounds; round++ {
				result, renderErr := sandbox.Evaluate(context.Background(), compiled, map[string]impl.Value{
					"Name": strValue(name),
				})
				if renderErr != nil {
					errs <- fmt.Errorf("worker %d round %d: %w", id, round, renderErr)
					return
				}
				if result.Output != want {
					errs <- fmt.Errorf("worker %d output = %q, want %q", id, result.Output, want)
					return
				}
				reports <- concurrentEvalReport{
					worker:   id,
					nodes:    result.Nodes,
					calls:    result.CapabilityCalls,
					outBytes: len(result.Output),
					output:   result.Output,
				}
			}
		}(worker)
	}
	workersWG.Wait()
	close(reports)
	close(errs)
	close(samplingDone)
	samplerWG.Wait()
	for err := range errs {
		t.Fatal(err)
	}

	var sumNodes, sumCalls, sumBytes int
	workerOutputs := make(map[int]int)
	for report := range reports {
		sumNodes += report.nodes
		sumCalls += report.calls
		sumBytes += report.outBytes
		workerOutputs[report.worker]++
	}
	if len(workerOutputs) != workers {
		t.Fatalf("active workers = %d, want %d", len(workerOutputs), workers)
	}
	stats := sandbox.Stats()
	if stats.Evaluations != totalCalls || stats.Succeeded != totalCalls {
		t.Fatalf("stats evaluations/succeeded = %d/%d, want %d", stats.Evaluations, stats.Succeeded, totalCalls)
	}
	if stats.NodesVisited != sumNodes || stats.OutputBytes != sumBytes {
		t.Fatalf("aggregate stats nodes/output = %d/%d; collected %d/%d", stats.NodesVisited, stats.OutputBytes, sumNodes, sumBytes)
	}
	traces := sandbox.Traces()
	if len(traces) != totalCalls {
		t.Fatalf("traces = %d, want %d", len(traces), totalCalls)
	}
	seenSeq := make(map[int]struct{}, len(traces))
	sumTraceCalls := 0
	for index, trace := range traces {
		if trace.Seq != index+1 || trace.State != impl.StateSucceeded {
			t.Fatalf("trace %d = %+v", index, trace)
		}
		if _, duplicate := seenSeq[trace.Seq]; duplicate {
			t.Fatalf("duplicate trace seq %d", trace.Seq)
		}
		seenSeq[trace.Seq] = struct{}{}
		sumTraceCalls += trace.CapabilityCalls
	}
	if sumTraceCalls != totalCalls || sumCalls != totalCalls {
		t.Fatalf("capability calls traces/results = %d/%d, want %d", sumTraceCalls, sumCalls, totalCalls)
	}
	t.Logf("shared-template concurrency OK: workers=%d rounds=%d calls=%d nodes=%d bytes=%d traces=%d", workers, rounds, totalCalls, sumNodes, sumBytes, len(traces))

	renderSandbox := newSandbox(impl.SandboxConfig{MaxNodes: 64})
	const renderWorkers = 16
	const renderRounds = 25
	var renderWG sync.WaitGroup
	renderErrs := make(chan error, renderWorkers)
	for worker := 0; worker < renderWorkers; worker++ {
		renderWG.Add(1)
		go func(id int) {
			defer renderWG.Done()
			name := fmt.Sprintf("r%02d", id)
			want := strings.ToUpper(name) + "/" + name
			for round := 0; round < renderRounds; round++ {
				output, err := renderSandbox.Render(context.Background(), source, map[string]impl.Value{"Name": strValue(name)})
				if err != nil {
					renderErrs <- fmt.Errorf("render worker %d: %w", id, err)
					return
				}
				if output != want {
					renderErrs <- fmt.Errorf("render worker %d output=%q want %q", id, output, want)
					return
				}
			}
		}(worker)
	}
	renderWG.Wait()
	close(renderErrs)
	for err := range renderErrs {
		t.Fatal(err)
	}
	renderStats := renderSandbox.Stats()
	if renderStats.Succeeded != renderWorkers*renderRounds || renderStats.Evaluations != renderWorkers*renderRounds {
		t.Fatalf("Render concurrency stats = %+v", renderStats)
	}
}

func TestTemplateAcceptanceCancelTimeoutInterleaving(t *testing.T) {
	sandbox := newSandbox(impl.SandboxConfig{})
	source := `{{ upper .Name }}`
	data := map[string]impl.Value{"Name": strValue("go")}
	const rounds = 100
	for round := 0; round < rounds; round++ {
		canceledCtx, cancelCanceled := context.WithCancel(context.Background())
		cancelCanceled()
		output, err := sandbox.Render(canceledCtx, source, data)
		if !errors.Is(err, impl.ErrCanceled) || output != "" {
			t.Fatalf("cancel round %d output=%q err=%v", round, output, err)
		}
		cancelCanceled()

		deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Millisecond))
		output, err = sandbox.Render(deadlineCtx, source, data)
		if !errors.Is(err, impl.ErrTimeout) || output != "" {
			t.Fatalf("deadline round %d output=%q err=%v", round, output, err)
		}
		cancelDeadline()

		output, err = sandbox.Render(context.Background(), source, data)
		if err != nil || output != "GO" {
			t.Fatalf("success round %d output=%q err=%v", round, output, err)
		}

		cancelThenTimeoutCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		cancel()
		_, err = sandbox.Render(cancelThenTimeoutCtx, source, data)
		if !errors.Is(err, impl.ErrCanceled) {
			t.Fatalf("cancel-after-timeout-context round %d err=%v, want ErrCanceled", round, err)
		}
		cancel()
	}
	stats := sandbox.Stats()
	if stats.Canceled != rounds*2 || stats.Timeouts != rounds || stats.Succeeded != rounds {
		t.Fatalf("classification stats = %+v", stats)
	}
	if stats.Evaluations != rounds*4 {
		t.Fatalf("evaluations = %d, want %d", stats.Evaluations, rounds*4)
	}
}

func TestTemplateAcceptanceEdgeInputsDoNotPanic(t *testing.T) {
	sandbox := newSandbox(impl.SandboxConfig{})
	sources := []string{
		"",
		"   \n\t",
		"{{}}",
		"{{   }}",
		"{{ .A",
		"}}",
		"{{ .A ] }}",
		"{{ .A[ }}",
		"{{ .A[999] }}",
		"{{ .Items[-1] }}",
		"{{ .Items[\"missing\"] }}",
		"{{ .Missing }}",
		"{{ .Items[5] }}",
		"{{ .Items[0] }}",
		"{{ .Items[1] }}",
		"{{ .Items[2] }}",
		"{{ nil }}",
		"{{ true }}",
		"{{ 123.45 }}",
	}
	data := map[string]impl.Value{
		"A":     strValue("abc"),
		"Items": listValue("a", "b"),
	}
	for _, source := range sources {
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("Compile(%q) panicked: %v", source, recovered)
				}
			}()
			_, _ = sandbox.Compile(source)
			_, _ = sandbox.Render(context.Background(), source, data)
		}()
	}

	duplicateSandbox := newSandbox(impl.SandboxConfig{Capabilities: []string{" upper ", "UPPER", "upper"}})
	if caps := duplicateSandbox.Capabilities(); len(caps) != 1 || caps[0] != "upper" {
		t.Fatalf("normalized caps = %v, want [upper]", caps)
	}
	output, err := duplicateSandbox.Render(context.Background(), `{{ UPPER .Name }}`, map[string]impl.Value{"Name": strValue("go")})
	if err != nil || output != "GO" {
		t.Fatalf("normalized uppercase capability render = %q/%v", output, err)
	}
	if err := duplicateSandbox.AllowCapability(" UPPER "); err != nil {
		t.Fatalf("duplicate normalized AllowCapability failed: %v", err)
	}
}

func TestTemplateAcceptanceHardConfigCeilings(t *testing.T) {
	sandbox := newSandbox(impl.SandboxConfig{
		MaxTemplateBytes: 100000,
		MaxDepth:         100,
		MaxNodes:         10000,
		MaxOutputBytes:   100000,
		Timeout:          time.Second,
		Capabilities:     []string{"upper"},
	})
	cfg := sandbox.Config()
	if cfg.MaxDepth != 8 || cfg.MaxNodes != 256 || cfg.MaxOutputBytes != 4096 || cfg.Timeout != 50*time.Millisecond {
		t.Fatalf("effective ceilings = depth=%d nodes=%d output=%d timeout=%v", cfg.MaxDepth, cfg.MaxNodes, cfg.MaxOutputBytes, cfg.Timeout)
	}
	if _, err := sandbox.Render(context.Background(), strings.Repeat("x", 100001), nil); !errors.Is(err, impl.ErrInputTooLarge) {
		t.Fatalf("oversized source error = %v; want ErrInputTooLarge", err)
	}
}

func TestTemplateAcceptanceLongSoakConcurrentInterleave(t *testing.T) {
	if os.Getenv("TEMPLATE_LONG_SOAK") == "" {
		t.Skip("set TEMPLATE_LONG_SOAK=1 to run the long concurrent soak")
	}
	rounds := 500
	if raw := os.Getenv("TEMPLATE_SOAK_ROUNDS"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			rounds = parsed
		}
	}
	const workers = 32
	total := workers * rounds
	sandbox := newSandbox(impl.SandboxConfig{})
	errs := make(chan error, total)
	var wg sync.WaitGroup

	stopSnapshot := make(chan struct{})
	var snapshotWG sync.WaitGroup
	snapshotWG.Add(1)
	go func() {
		defer snapshotWG.Done()
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopSnapshot:
				return
			case <-ticker.C:
				if _, err := sandbox.Snapshot(); err != nil {
					errs <- fmt.Errorf("concurrent snapshot: %w", err)
					return
				}
			}
		}
	}()

	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			name := fmt.Sprintf("soak-%02d", id)
			data := map[string]impl.Value{"Name": strValue(name)}
			for round := 0; round < rounds; round++ {
				mode := (id + round) % 4
				switch mode {
				case 0:
					output, err := sandbox.Render(context.Background(), `{{ upper .Name }}`, data)
					if err != nil || output != strings.ToUpper(name) {
						errs <- fmt.Errorf("success worker=%d round=%d output=%q err=%w", id, round, output, err)
						return
					}
				case 1:
					output, err := sandbox.Render(context.Background(), `{{ .Name.__class__ }}`, data)
					if !errors.Is(err, impl.ErrEscapeAttempt) || output != "" {
						errs <- fmt.Errorf("attack worker=%d round=%d output=%q err=%w", id, round, output, err)
						return
					}
				case 2:
					ctx, cancel := context.WithCancel(context.Background())
					cancel()
					output, err := sandbox.Render(ctx, `{{ upper .Name }}`, data)
					if !errors.Is(err, impl.ErrCanceled) || output != "" {
						cancel()
						errs <- fmt.Errorf("cancel worker=%d round=%d output=%q err=%w", id, round, output, err)
						return
					}
					cancel()
				case 3:
					ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Millisecond))
					output, err := sandbox.Render(ctx, `{{ upper .Name }}`, data)
					if !errors.Is(err, impl.ErrTimeout) || output != "" {
						cancel()
						errs <- fmt.Errorf("timeout worker=%d round=%d output=%q err=%w", id, round, output, err)
						return
					}
					cancel()
				}
			}
		}(worker)
	}
	wg.Wait()
	close(stopSnapshot)
	snapshotWG.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	stats := sandbox.Stats()
	expectedPerMode := total / 4
	if stats.Evaluations != total || stats.Succeeded != expectedPerMode || stats.Rejected != expectedPerMode ||
		stats.EscapeBlocked != expectedPerMode || stats.Canceled != expectedPerMode || stats.Timeouts != expectedPerMode {
		t.Fatalf("soak stats = %+v; total=%d perMode=%d", stats, total, expectedPerMode)
	}
	snapshot, err := sandbox.Snapshot()
	if err != nil {
		t.Fatalf("final Snapshot: %v", err)
	}
	restored := newSandbox(impl.SandboxConfig{})
	if err := restored.Restore(snapshot); err != nil {
		t.Fatalf("Restore soak snapshot: %v", err)
	}
	if got, want := restored.Stats(), sandbox.Stats(); got != want {
		t.Fatalf("restored stats = %+v, want %+v", got, want)
	}
	if got, want := len(restored.Traces()), len(sandbox.Traces()); got != want {
		t.Fatalf("restored traces=%d want %d", got, want)
	}
	t.Logf("long soak OK total=%d stats=%+v retainedTraces=%d", total, stats, len(sandbox.Traces()))
}

func FuzzTemplateSandboxNoPanic(f *testing.F) {
	f.Add(`{{ .Name }}`)
	f.Add(`{{ upper .Name | lower }}`)
	f.Add(`{{ .Items[0] }}`)
	f.Add(`{{ .Name.__class__ }}`)
	f.Add(`{{ html .Markup }}`)
	f.Fuzz(func(t *testing.T, source string) {
		sandbox := newSandbox(impl.SandboxConfig{})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		_, _ = sandbox.Render(ctx, source, map[string]impl.Value{
			"Name":   strValue("fuzz"),
			"Markup": strValue(`<script>"&</script>`),
			"Items":  listValue("a", "b"),
		})
	})
}

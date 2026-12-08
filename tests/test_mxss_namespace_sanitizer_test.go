package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch68-go-safety-vuln-04"
)

func sanitizerConfig() impl.SanitizerConfig {
	return impl.SanitizerConfig{MaxNodes: 64, MaxDepth: 8, MaxAttrLen: 64, MaxReparseRounds: 2}
}

func sanitizerRules() []impl.AllowRule {
	return []impl.AllowRule{
		{NS: "html", Name: "p", Attrs: []string{"title", "class"}},
		{NS: "html", Name: "strong"},
		{NS: "html", Name: "a", Attrs: []string{"href"}},
		{NS: "html", Name: "div"},
		{NS: "svg", Name: "svg", Attrs: []string{"viewBox"}},
		{NS: "svg", Name: "circle", Attrs: []string{"r"}},
	}
}

func newSanitizer(t *testing.T) *impl.MxssNamespaceSanitizer {
	t.Helper()
	s, err := impl.NewMxssNamespaceSanitizer(sanitizerConfig())
	if err != nil {
		t.Fatalf("NewMxssNamespaceSanitizer: %v", err)
	}
	if err := s.SetWhitelist("v1", sanitizerRules()); err != nil {
		t.Fatalf("SetWhitelist: %v", err)
	}
	return s
}

func mustSanitize(t *testing.T, s *impl.MxssNamespaceSanitizer, tokens []impl.RawToken) impl.SanitizeResult {
	t.Helper()
	res, err := s.Sanitize(tokens)
	if err != nil {
		t.Fatalf("Sanitize: %v", err)
	}
	return res
}

func TestConfigRejectsInvalidLimits(t *testing.T) {
	cfg := sanitizerConfig()
	cfg.MaxDepth = 0
	if _, err := impl.NewMxssNamespaceSanitizer(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewMxssNamespaceSanitizer with zero depth = %v, want ErrInvalidConfig", err)
	}
	cfg = sanitizerConfig()
	cfg.MaxReparseRounds = -1
	if _, err := impl.NewMxssNamespaceSanitizer(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("NewMxssNamespaceSanitizer with negative reparse rounds = %v, want ErrInvalidConfig", err)
	}
}

func TestWhitelistRequiresVersion(t *testing.T) {
	s, err := impl.NewMxssNamespaceSanitizer(sanitizerConfig())
	if err != nil {
		t.Fatalf("NewMxssNamespaceSanitizer: %v", err)
	}
	if err := s.SetWhitelist("", []impl.AllowRule{{NS: "html", Name: "p"}}); !errors.Is(err, impl.ErrInvalidWhitelist) {
		t.Fatalf("SetWhitelist with empty version = %v, want ErrInvalidWhitelist", err)
	}
	if got := s.WhitelistVersion(); got != "" {
		t.Fatalf("WhitelistVersion = %q, want an empty version after a rejected registration", got)
	}
	if _, err := s.Sanitize([]impl.RawToken{{Kind: impl.TextToken, Text: "x"}}); !errors.Is(err, impl.ErrNoWhitelist) {
		t.Fatalf("Sanitize without a whitelist = %v, want ErrNoWhitelist", err)
	}
}

func TestSanitizeKeepsAllowedElements(t *testing.T) {
	s := newSanitizer(t)
	res := mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "p", Attrs: []impl.Attr{{Name: "title", Value: "x"}}},
		{Kind: impl.ElementToken, Name: "strong"},
		{Kind: impl.TextToken, Text: "hi"},
		{Kind: impl.EndToken, Name: "strong"},
		{Kind: impl.EndToken, Name: "p"},
	})
	if res.Fallback || res.Mutated {
		t.Fatalf("result = %+v, want a clean non-fallback output", res)
	}
	if res.Serialized != `<p title="x"><strong>hi</strong></p>` {
		t.Fatalf("Serialized = %q, want the canonical cleaned markup", res.Serialized)
	}
	if res.Nodes != 3 || res.RemovedNodes != 0 || res.DroppedAttrs != 0 {
		t.Fatalf("counts = nodes %d removed %d dropped %d, want 3/0/0", res.Nodes, res.RemovedNodes, res.DroppedAttrs)
	}
	if res.Version != "v1" {
		t.Fatalf("Version = %q, want v1", res.Version)
	}
	tree := s.Tree()
	if len(tree) != 1 || tree[0].Name != "p" || len(tree[0].Children) != 1 || tree[0].Children[0].Name != "strong" {
		t.Fatalf("Tree() = %+v, want p containing strong", tree)
	}
}

func TestDisallowedElementRemoved(t *testing.T) {
	s := newSanitizer(t)
	res := mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "div"},
		{Kind: impl.ElementToken, Name: "script"},
		{Kind: impl.TextToken, Text: "alert(1)"},
		{Kind: impl.EndToken, Name: "script"},
		{Kind: impl.EndToken, Name: "div"},
	})
	if res.Fallback {
		t.Fatalf("result = %+v, want a cleaned document without a fallback", res)
	}
	if res.Serialized != "<div></div>" {
		t.Fatalf("Serialized = %q, want the script subtree removed", res.Serialized)
	}
	if res.RemovedNodes != 1 {
		t.Fatalf("RemovedNodes = %d, want 1 removed element", res.RemovedNodes)
	}
	tree := s.Tree()
	if len(tree) != 1 || len(tree[0].Children) != 0 {
		t.Fatalf("Tree() = %+v, want div without children", tree)
	}
}

func TestEventAttributeDropped(t *testing.T) {
	s := newSanitizer(t)
	res := mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "p", Attrs: []impl.Attr{{Name: "onclick", Value: "steal()"}, {Name: "title", Value: "ok"}}},
		{Kind: impl.TextToken, Text: "body"},
		{Kind: impl.EndToken, Name: "p"},
	})
	if res.DroppedAttrs != 1 {
		t.Fatalf("DroppedAttrs = %d, want 1 dropped event attribute", res.DroppedAttrs)
	}
	if res.Serialized != `<p title="ok">body</p>` {
		t.Fatalf("Serialized = %q, want only the allowed title attribute", res.Serialized)
	}
}

func TestUnsafeAttributeValueDropped(t *testing.T) {
	s := newSanitizer(t)
	res := mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "a", Attrs: []impl.Attr{{Name: "href", Value: "javascript:alert(1)"}}},
		{Kind: impl.TextToken, Text: "link"},
		{Kind: impl.EndToken, Name: "a"},
	})
	if res.DroppedAttrs != 1 {
		t.Fatalf("DroppedAttrs = %d, want the javascript value dropped", res.DroppedAttrs)
	}
	if res.Serialized != "<a>link</a>" {
		t.Fatalf("Serialized = %q, want the unsafe href removed", res.Serialized)
	}
}

func TestSVGSubtreeUsesSVGNamespace(t *testing.T) {
	s := newSanitizer(t)
	res := mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "svg", Attrs: []impl.Attr{{Name: "viewBox", Value: "0 0 4 4"}}},
		{Kind: impl.ElementToken, Name: "circle", Attrs: []impl.Attr{{Name: "r", Value: "2"}}},
		{Kind: impl.EndToken, Name: "circle"},
		{Kind: impl.EndToken, Name: "svg"},
	})
	if res.Fallback {
		t.Fatalf("result = %+v, want a clean svg document", res)
	}
	tree := s.Tree()
	if len(tree) != 1 || tree[0].NS != "svg" || tree[0].Name != "svg" {
		t.Fatalf("Tree() root = %+v, want the svg namespace", tree)
	}
	if len(tree[0].Children) != 1 || tree[0].Children[0].NS != "svg" || tree[0].Children[0].Name != "circle" {
		t.Fatalf("Tree() child = %+v, want a circle in the svg namespace", tree[0].Children)
	}
	want := `<svg:svg viewBox="0 0 4 4"><svg:circle r="2"></svg:circle></svg:svg>`
	if res.Serialized != want {
		t.Fatalf("Serialized = %q, want %q", res.Serialized, want)
	}
}

func TestMalformedMarkupRejected(t *testing.T) {
	s := newSanitizer(t)
	_, err := s.Sanitize([]impl.RawToken{
		{Kind: impl.ElementToken, Name: "p"},
		{Kind: impl.EndToken, Name: "div"},
	})
	if !errors.Is(err, impl.ErrMalformedMarkup) {
		t.Fatalf("Sanitize with a mismatched end tag = %v, want ErrMalformedMarkup", err)
	}
	if _, ok := s.Last(); ok {
		t.Fatalf("Last() reported a published result after a malformed input")
	}
	if len(s.Tree()) != 0 {
		t.Fatalf("Tree() = %+v, want no half published tree", s.Tree())
	}
}

func TestCommentAndTemplateDropped(t *testing.T) {
	s := newSanitizer(t)
	res := mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.CommentToken, Text: "hidden"},
		{Kind: impl.TemplateToken, Text: "<p>tpl</p>"},
		{Kind: impl.ElementToken, Name: "p"},
		{Kind: impl.TextToken, Text: "ok"},
		{Kind: impl.EndToken, Name: "p"},
	})
	if res.Fallback {
		t.Fatalf("result = %+v, want a clean document", res)
	}
	if res.Serialized != "<p>ok</p>" {
		t.Fatalf("Serialized = %q, want comments and templates removed", res.Serialized)
	}
	if res.Nodes != 4 {
		t.Fatalf("Nodes = %d, want the comment and template counted", res.Nodes)
	}
	if len(s.Tree()) != 1 {
		t.Fatalf("Tree() = %+v, want only the p element", s.Tree())
	}
}

func TestSerializeIsCanonical(t *testing.T) {
	s := newSanitizer(t)
	res := mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "p", Attrs: []impl.Attr{{Name: "title", Value: "b"}, {Name: "class", Value: "a"}}},
		{Kind: impl.TextToken, Text: "x<y"},
		{Kind: impl.EndToken, Name: "p"},
	})
	want := `<p class="a" title="b">x&lt;y</p>`
	if res.Serialized != want {
		t.Fatalf("Serialized = %q, want %q", res.Serialized, want)
	}
	out, err := s.Serialize()
	if err != nil {
		t.Fatalf("Serialize: %v", err)
	}
	if out != want {
		t.Fatalf("Serialize() = %q, want %q", out, want)
	}
	tree, err := s.Reparse(out)
	if err != nil {
		t.Fatalf("Reparse: %v", err)
	}
	if diff := s.Diff(s.Tree(), tree); len(diff) != 0 {
		t.Fatalf("Diff of a stable tree = %v, want no differences", diff)
	}
}

func TestNodeBudgetFallsBackToText(t *testing.T) {
	cfg := sanitizerConfig()
	cfg.MaxNodes = 2
	s, err := impl.NewMxssNamespaceSanitizer(cfg)
	if err != nil {
		t.Fatalf("NewMxssNamespaceSanitizer: %v", err)
	}
	if err := s.SetWhitelist("v1", sanitizerRules()); err != nil {
		t.Fatalf("SetWhitelist: %v", err)
	}
	res, err := s.Sanitize([]impl.RawToken{
		{Kind: impl.ElementToken, Name: "p"},
		{Kind: impl.ElementToken, Name: "p"},
		{Kind: impl.TextToken, Text: "hey"},
		{Kind: impl.EndToken, Name: "p"},
		{Kind: impl.EndToken, Name: "p"},
	})
	if !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("Sanitize over the node budget = %v, want ErrBudgetExceeded", err)
	}
	if !res.Fallback || res.Reason == "" {
		t.Fatalf("result = %+v, want a fallback with a reason", res)
	}
	for _, r := range res.Output {
		if r == '<' || r == '>' {
			t.Fatalf("Output = %q, want plain text without markup", res.Output)
		}
	}
	if stats := s.Stats(); stats.Fallbacks != 1 {
		t.Fatalf("stats = %+v, want one fallback", stats)
	}
}

func TestSnapshotRestore(t *testing.T) {
	s := newSanitizer(t)
	mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "p"},
		{Kind: impl.TextToken, Text: "snap"},
		{Kind: impl.EndToken, Name: "p"},
	})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	other := newSanitizer(t)
	if err := other.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !reflect.DeepEqual(s.Stats(), other.Stats()) {
		t.Fatalf("stats after restore = %+v, want %+v", other.Stats(), s.Stats())
	}
	want, ok := s.Last()
	got, ok2 := other.Last()
	if !ok || !ok2 {
		t.Fatalf("Last() missing after restore: original %v restored %v", ok, ok2)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Last() after restore = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(s.Tree(), other.Tree()) {
		t.Fatalf("Tree() after restore differs from the saved tree")
	}
}

func TestRestoreVersionMismatch(t *testing.T) {
	s := newSanitizer(t)
	mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "p"},
		{Kind: impl.EndToken, Name: "p"},
	})
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if err := s.SetWhitelist("v2", sanitizerRules()); err != nil {
		t.Fatalf("SetWhitelist: %v", err)
	}
	if err := s.Restore(data); !errors.Is(err, impl.ErrVersionMismatch) {
		t.Fatalf("Restore under a newer whitelist = %v, want ErrVersionMismatch", err)
	}
	if err := s.Restore([]byte("{")); err == nil {
		t.Fatalf("Restore of corrupted data returned no error")
	}
}

func TestStatsCounters(t *testing.T) {
	s := newSanitizer(t)
	mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "p"},
		{Kind: impl.TextToken, Text: "one"},
		{Kind: impl.EndToken, Name: "p"},
	})
	mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "div"},
		{Kind: impl.ElementToken, Name: "script"},
		{Kind: impl.EndToken, Name: "script"},
		{Kind: impl.EndToken, Name: "div"},
	})
	stats := s.Stats()
	if stats.Inputs != 2 || stats.Cleaned != 2 || stats.Fallbacks != 0 {
		t.Fatalf("stats = %+v, want two inputs and two clean outputs", stats)
	}
	if stats.Removed != 1 {
		t.Fatalf("stats = %+v, want one removed element", stats)
	}
}

func TestResetClearsState(t *testing.T) {
	s := newSanitizer(t)
	mustSanitize(t, s, []impl.RawToken{
		{Kind: impl.ElementToken, Name: "p"},
		{Kind: impl.EndToken, Name: "p"},
	})
	s.Reset()
	if got := s.WhitelistVersion(); got != "" {
		t.Fatalf("WhitelistVersion after Reset = %q, want empty", got)
	}
	if _, ok := s.Last(); ok {
		t.Fatalf("Last() still reports a result after Reset")
	}
	if len(s.Tree()) != 0 {
		t.Fatalf("Tree() after Reset = %+v, want empty", s.Tree())
	}
	if stats := s.Stats(); stats.Inputs != 0 || stats.Cleaned != 0 || stats.Fallbacks != 0 {
		t.Fatalf("stats after Reset = %+v, want zero counters", stats)
	}
}

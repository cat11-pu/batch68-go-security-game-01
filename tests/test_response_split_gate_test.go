package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch68-go-safety-vuln-10"
)

func baseSplitConfig() impl.SplitConfig {
	return impl.SplitConfig{
		MaxFields:      8,
		MaxNameBytes:   32,
		MaxValueBytes:  64,
		MaxHeaderBytes: 512,
		MaxRewrites:    4,
	}
}

func newSplitGate(cfg impl.SplitConfig) *impl.ResponseSplitGate {
	return impl.NewResponseSplitGate(cfg)
}

func mustRegister(t *testing.T, g *impl.ResponseSplitGate, id, status string, fields []impl.HeaderField) {
	t.Helper()
	if err := g.Register(id, status, fields); err != nil {
		t.Fatalf("Register(%q) failed: %v", id, err)
	}
}

func TestRegisterValidation(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	if err := g.Register("", "HTTP/1.1 200 OK", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank id error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Register("r1", "", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank status error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Register("r1", "BOGUS 200", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("bad protocol error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", nil)
	if err := g.Register("r1", "HTTP/1.1 204 No Content", nil); !errors.Is(err, impl.ErrResponseExists) {
		t.Fatalf("duplicate response error = %v, want ErrResponseExists", err)
	}
}

func TestFieldNameValidation(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	if err := g.ValidateFieldName("X-Trace-Id"); err != nil {
		t.Fatalf("valid name rejected: %v", err)
	}
	for _, name := range []string{"", "Bad Name", "X:Trace"} {
		if err := g.ValidateFieldName(name); !errors.Is(err, impl.ErrBadFieldName) {
			t.Fatalf("name %q error = %v, want ErrBadFieldName", name, err)
		}
	}
}

func TestFieldValueValidation(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	if err := g.ValidateFieldValue("plain value"); err != nil {
		t.Fatalf("valid value rejected: %v", err)
	}
	if err := g.ValidateFieldValue("bad\x00value"); !errors.Is(err, impl.ErrBadFieldValue) {
		t.Fatalf("NUL value error = %v, want ErrBadFieldValue", err)
	}
	if err := g.ValidateFieldValue("bad\x7fvalue"); !errors.Is(err, impl.ErrBadFieldValue) {
		t.Fatalf("DEL value error = %v, want ErrBadFieldValue", err)
	}
}

func TestNormalizeFoldedValue(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	got, err := g.NormalizeFolded("first\r\n second")
	if err != nil {
		t.Fatalf("NormalizeFolded failed: %v", err)
	}
	if got != "first second" {
		t.Fatalf("folded value = %q, want %q", got, "first second")
	}
	got, err = g.NormalizeFolded("a\r\n\t   b")
	if err != nil {
		t.Fatalf("NormalizeFolded failed: %v", err)
	}
	if got != "a b" {
		t.Fatalf("multi space fold = %q, want %q", got, "a b")
	}
	if _, err := g.NormalizeFolded("a\r\nb"); !errors.Is(err, impl.ErrBadFieldValue) {
		t.Fatalf("bare line boundary error = %v, want ErrBadFieldValue", err)
	}
}

func TestFoldedValueStored(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", []impl.HeaderField{
		{Name: "X-Note", Value: "first\r\n second"},
	})
	merged, err := g.MergedFields("r1")
	if err != nil {
		t.Fatalf("MergedFields failed: %v", err)
	}
	if len(merged) != 1 || merged[0].Value != "first second" {
		t.Fatalf("stored fields = %+v, want the folded value collapsed", merged)
	}
	if stats := g.Stats(); stats.Folded != 1 || stats.Responses != 1 {
		t.Fatalf("stats = %+v, want one folded response", stats)
	}
}

func TestDistinctFieldOrder(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", []impl.HeaderField{
		{Name: "X-A", Value: "1"},
		{Name: "X-B", Value: "2"},
		{Name: "X-C", Value: "3"},
	})
	merged, err := g.MergedFields("r1")
	if err != nil {
		t.Fatalf("MergedFields failed: %v", err)
	}
	if len(merged) != 3 || merged[0].Name != "X-A" || merged[1].Name != "X-B" || merged[2].Name != "X-C" {
		t.Fatalf("merged fields = %+v, want the declaration order kept", merged)
	}
	values, err := g.FieldValues("r1", "X-B")
	if err != nil {
		t.Fatalf("FieldValues failed: %v", err)
	}
	if len(values) != 1 || values[0] != "2" {
		t.Fatalf("field values = %v, want [2]", values)
	}
}

func TestRegisterFieldBudget(t *testing.T) {
	cfg := baseSplitConfig()
	cfg.MaxFields = 2
	g := newSplitGate(cfg)
	err := g.Register("r1", "HTTP/1.1 200 OK", []impl.HeaderField{
		{Name: "X-A", Value: "1"},
		{Name: "X-B", Value: "2"},
		{Name: "X-C", Value: "3"},
	})
	if !errors.Is(err, impl.ErrFieldBudget) {
		t.Fatalf("field budget error = %v, want ErrFieldBudget", err)
	}
	if stats := g.Stats(); stats.BudgetRejects != 1 {
		t.Fatalf("budget rejects = %d, want 1", stats.BudgetRejects)
	}
}

func TestRegisterHeaderBudget(t *testing.T) {
	cfg := baseSplitConfig()
	cfg.MaxHeaderBytes = 32
	cfg.MaxValueBytes = 128
	g := newSplitGate(cfg)
	err := g.Register("r1", "HTTP/1.1 200 OK", []impl.HeaderField{
		{Name: "X-Long-A", Value: strings.Repeat("a", 20)},
		{Name: "X-Long-B", Value: strings.Repeat("b", 20)},
	})
	if !errors.Is(err, impl.ErrHeaderBudget) {
		t.Fatalf("header budget error = %v, want ErrHeaderBudget", err)
	}
}

func TestSendJoinsSingleSeparator(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", []impl.HeaderField{
		{Name: "X-A", Value: "1"},
		{Name: "X-B", Value: "2"},
	})
	data, err := g.Send("r1")
	if err != nil {
		t.Fatalf("Send failed: %v", err)
	}
	want := "HTTP/1.1 200 OK\r\nX-A: 1\r\nX-B: 2\r\n\r\n"
	if string(data) != want {
		t.Fatalf("sent head = %q, want %q", string(data), want)
	}
	if strings.Count(string(data), "\r\n\r\n") != 1 || !strings.HasSuffix(string(data), "\r\n\r\n") {
		t.Fatalf("sent head = %q, want exactly one separator and one terminator", string(data))
	}
	if stats := g.Stats(); stats.Sent != 1 {
		t.Fatalf("sent = %d, want 1", stats.Sent)
	}
}

func TestSendUnknownAndClosed(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	if _, err := g.Send("ghost"); !errors.Is(err, impl.ErrUnknownResponse) {
		t.Fatalf("unknown send error = %v, want ErrUnknownResponse", err)
	}
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", nil)
	if err := g.Close("r1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := g.Send("r1"); !errors.Is(err, impl.ErrResponseClosed) {
		t.Fatalf("send after close error = %v, want ErrResponseClosed", err)
	}
	if _, ok := g.BlockOf("r1"); ok {
		t.Fatal("closed response still visible")
	}
}

func TestRewriteThroughProxyRebuilds(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", []impl.HeaderField{
		{Name: "X-A", Value: "1"},
		{Name: "X-B", Value: "2"},
	})
	block, err := g.RewriteThroughProxy("r1")
	if err != nil {
		t.Fatalf("RewriteThroughProxy failed: %v", err)
	}
	if !block.Rewritten {
		t.Fatal("rewritten block not marked")
	}
	if len(block.Fields) != 2 || block.Fields[0].Name != "X-A" || block.Fields[1].Name != "X-B" {
		t.Fatalf("rewritten fields = %+v, want the parsed fields kept in order", block.Fields)
	}
	if block.RawDigest == "" {
		t.Fatal("rewritten block lost the original digest")
	}
	stored, ok := g.BlockOf("r1")
	if !ok || !stored.Rewritten {
		t.Fatalf("stored block = %+v, %v, want a rewritten block", stored, ok)
	}
	if stats := g.Stats(); stats.Rewrites != 1 {
		t.Fatalf("rewrites = %d, want 1", stats.Rewrites)
	}
}

func TestConcurrentRegisterAndSend(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	const workers = 20
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(slot int) {
			defer wg.Done()
			id := "resp-" + string(rune('a'+slot))
			errs[slot] = g.Register(id, "HTTP/1.1 200 OK", []impl.HeaderField{{Name: "X-Slot", Value: id}})
			if errs[slot] != nil {
				return
			}
			_, errs[slot] = g.Send(id)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d error: %v", i, err)
		}
	}
	stats := g.Stats()
	if stats.Responses != workers || stats.Sent != workers {
		t.Fatalf("stats = %+v, want %d responses sent", stats, workers)
	}
}

func TestSnapshotRestoreKeepsBlocks(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", []impl.HeaderField{
		{Name: "X-A", Value: "1"},
		{Name: "X-B", Value: "2"},
	})
	if _, err := g.RewriteThroughProxy("r1"); err != nil {
		t.Fatalf("RewriteThroughProxy failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSplitGate(baseSplitConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	block, ok := restored.BlockOf("r1")
	if !ok || !block.Rewritten || len(block.Fields) != 2 {
		t.Fatalf("restored block = %+v, %v, want the rewritten block", block, ok)
	}
	head, err := restored.Send("r1")
	if err != nil {
		t.Fatalf("Send after restore failed: %v", err)
	}
	if string(head) != "HTTP/1.1 200 OK\r\nX-A: 1\r\nX-B: 2\r\n\r\n" {
		t.Fatalf("restored head = %q", string(head))
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", []impl.HeaderField{{Name: "X-A", Value: "1"}})
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.BlockOf("r1"); !ok {
		t.Fatal("response lost after a rejected restore")
	}
	if _, err := g.Send("r1"); err != nil {
		t.Fatalf("Send after rejected restore failed: %v", err)
	}
}

func TestStatsCounters(t *testing.T) {
	g := newSplitGate(baseSplitConfig())
	mustRegister(t, g, "r1", "HTTP/1.1 200 OK", nil)
	mustRegister(t, g, "r2", "HTTP/1.1 201 Created", nil)
	if err := g.Register("r3", "HTTP/1.1 200 OK", []impl.HeaderField{{Name: "Bad Name", Value: "x"}}); !errors.Is(err, impl.ErrBadFieldName) {
		t.Fatalf("bad name error = %v, want ErrBadFieldName", err)
	}
	if err := g.Register("r4", "HTTP/1.1 200 OK", []impl.HeaderField{{Name: "X-A", Value: "bad\x00value"}}); !errors.Is(err, impl.ErrBadFieldValue) {
		t.Fatalf("bad value error = %v, want ErrBadFieldValue", err)
	}
	stats := g.Stats()
	if stats.Responses != 2 || stats.Rejected != 2 || stats.NameRejects != 1 || stats.ValueRejects != 1 {
		t.Fatalf("stats = %+v, want two registered and two rejected heads", stats)
	}
}

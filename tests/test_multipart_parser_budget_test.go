package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-multipart-parser-budget"
)

func testParserConfig() impl.Config {
	return impl.Config{
		MaxUploads:     3,
		MaxParts:       8,
		MaxPartBytes:   16,
		MaxHeaderBytes: 8,
		MaxDepth:       2,
		MaxTempFiles:   4,
		MaxTempBytes:   32,
		MaxScan:        2,
	}
}

func newParser(t *testing.T) *impl.MultipartBudgetParser {
	t.Helper()
	return impl.NewMultipartBudgetParser(testParserConfig())
}

func openUpload(t *testing.T, parser *impl.MultipartBudgetParser, upload string) impl.UploadView {
	t.Helper()
	view, err := parser.OpenUpload(upload)
	if err != nil {
		t.Fatalf("OpenUpload(%s): %v", upload, err)
	}
	return view
}

func beginPart(t *testing.T, parser *impl.MultipartBudgetParser, upload, name string, headerBytes int) impl.PartView {
	t.Helper()
	view, err := parser.BeginPart(upload, name, headerBytes)
	if err != nil {
		t.Fatalf("BeginPart(%s, %s): %v", upload, name, err)
	}
	return view
}

func writePart(t *testing.T, parser *impl.MultipartBudgetParser, upload, name, payload string) impl.PartView {
	t.Helper()
	view, err := parser.WritePart(upload, name, payload)
	if err != nil {
		t.Fatalf("WritePart(%s, %s): %v", upload, name, err)
	}
	return view
}

func endPart(t *testing.T, parser *impl.MultipartBudgetParser, upload, name string) impl.PartView {
	t.Helper()
	view, err := parser.EndPart(upload, name)
	if err != nil {
		t.Fatalf("EndPart(%s, %s): %v", upload, name, err)
	}
	return view
}

func wantUploadNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if want == nil {
		if len(got) != 0 {
			t.Fatalf("%s = %v, want none", what, got)
		}
		return
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestNewParserReportsEmptyState(t *testing.T) {
	parser := impl.NewMultipartBudgetParser(testParserConfig())
	if got := parser.Config(); got != testParserConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testParserConfig())
	}
	if got := parser.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	wantUploadNames(t, "Uploads()", parser.Uploads(), nil)
	if view, ok := parser.Upload("u1"); ok || view.Upload != "" {
		t.Fatalf("Upload(u1) = %+v/%v, want an unknown upload", view, ok)
	}
	if view, ok := parser.Part("u1", "a"); ok || view.Name != "" {
		t.Fatalf("Part(u1, a) = %+v/%v, want an unknown part", view, ok)
	}
	if got := parser.Parts("u1"); len(got) != 0 {
		t.Fatalf("Parts(u1) = %v, want none", got)
	}
	if got := parser.TempFiles(); len(got) != 0 {
		t.Fatalf("TempFiles() = %v, want none", got)
	}
	if got := parser.Budget(); got != (impl.BudgetView{}) {
		t.Fatalf("Budget() = %+v, want zero usage", got)
	}
	if got := parser.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := parser.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := parser.LastParse(); got != (impl.ParseResult{}) {
		t.Fatalf("LastParse() = %+v, want zero", got)
	}
	if got := parser.LastAbort(); got != (impl.AbortReport{}) {
		t.Fatalf("LastAbort() = %+v, want zero", got)
	}
	if got := parser.LastClose(); got != (impl.CloseReport{}) {
		t.Fatalf("LastClose() = %+v, want zero", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate() on an empty parser: %v", err)
	}
}

func TestConfigureAcceptsShrink(t *testing.T) {
	parser := newParser(t)
	openUpload(t, parser, "u1")
	openUpload(t, parser, "u2")
	beginPart(t, parser, "u1", "a", 4)
	writePart(t, parser, "u1", "a", "abcd")
	endPart(t, parser, "u1", "a")
	shrink := impl.Config{
		MaxUploads:     1,
		MaxParts:       1,
		MaxPartBytes:   4,
		MaxHeaderBytes: 2,
		MaxDepth:       1,
		MaxTempFiles:   1,
		MaxTempBytes:   4,
		MaxScan:        1,
	}
	if err := parser.Configure(shrink); err != nil {
		t.Fatalf("Configure(%+v) above the live state: %v", shrink, err)
	}
	if got := parser.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := parser.Uploads(); len(got) != 2 {
		t.Fatalf("Uploads() after the shrink = %v, want both sessions kept", got)
	}
	if got := parser.Parts("u1"); len(got) != 1 {
		t.Fatalf("Parts(u1) after the shrink = %v, want the part kept", got)
	}
	if _, err := parser.BeginPart("u1", "b", 1); !errors.Is(err, impl.ErrPartLimit) {
		t.Fatalf("BeginPart above the shrunk part bound = %v, want ErrPartLimit", err)
	}
	if _, err := parser.OpenUpload("u3"); !errors.Is(err, impl.ErrUploadLimit) {
		t.Fatalf("OpenUpload above the shrunk upload bound = %v, want ErrUploadLimit", err)
	}
	if got := parser.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	stats := parser.Stats()
	if stats.Opened != 2 || stats.Begun != 1 || stats.Written != 1 || stats.Ended != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want two sessions and two rejections", stats)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConfigureRejectsInvalidBounds(t *testing.T) {
	parser := newParser(t)
	if err := parser.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	for index := 0; index < 8; index++ {
		cfg := testParserConfig()
		switch index {
		case 0:
			cfg.MaxUploads = -1
		case 1:
			cfg.MaxParts = 0
		case 2:
			cfg.MaxPartBytes = -1
		case 3:
			cfg.MaxHeaderBytes = 0
		case 4:
			cfg.MaxDepth = -1
		case 5:
			cfg.MaxTempFiles = 0
		case 6:
			cfg.MaxTempBytes = -1
		case 7:
			cfg.MaxScan = 0
		}
		if err := parser.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(broken %d) = %v, want ErrConfig", index, err)
		}
	}
	if got := parser.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := parser.Config(); got != testParserConfig() {
		t.Fatalf("Config() after rejected configures = %+v, want the original bounds", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenUploadAndAddParts(t *testing.T) {
	parser := newParser(t)
	opened := openUpload(t, parser, "u1")
	if opened != (impl.UploadView{Upload: "u1", State: impl.UploadOpen, Revision: 1}) {
		t.Fatalf("OpenUpload(u1) = %+v, want an open session", opened)
	}
	started := beginPart(t, parser, "u1", "a", 4)
	if started != (impl.PartView{
		Upload: "u1", Name: "a", Depth: 1, HeaderBytes: 4, State: impl.PartOpen, Revision: 2,
	}) {
		t.Fatalf("BeginPart(u1, a) = %+v, want an open part", started)
	}
	written := writePart(t, parser, "u1", "a", "hello")
	if written.Bytes != 5 || written.Revision != 3 {
		t.Fatalf("WritePart(u1, a) = %+v, want five payload bytes", written)
	}
	completed := endPart(t, parser, "u1", "a")
	if completed != (impl.PartView{
		Upload: "u1", Name: "a", Depth: 1, HeaderBytes: 4, Bytes: 5, State: impl.PartComplete, Temp: true, Revision: 4,
	}) {
		t.Fatalf("EndPart(u1, a) = %+v, want the part moved to one temporary file", completed)
	}
	if view, ok := parser.Upload("u1"); !ok || view != (impl.UploadView{
		Upload: "u1", Parts: 1, Open: 0, Depth: 1, Bytes: 5, TempFiles: 1, TempBytes: 5, State: impl.UploadOpen, Revision: 4,
	}) {
		t.Fatalf("Upload(u1) = %+v/%v, want one complete part", view, ok)
	}
	if got, ok := parser.Part("u1", "a"); !ok || got != completed {
		t.Fatalf("Part(u1, a) = %+v/%v, want %+v", got, ok, completed)
	}
	if got := parser.Parts("u1"); len(got) != 1 || got[0] != completed {
		t.Fatalf("Parts(u1) = %+v, want the complete part", got)
	}
	if got := parser.Budget(); got != (impl.BudgetView{Uploads: 1, Parts: 1, TempFiles: 1, TempBytes: 5}) {
		t.Fatalf("Budget() = %+v, want one session over one temporary file", got)
	}
	if got := parser.Summary(); got != (impl.Summary{Uploads: 1, Parts: 1, Open: 0, Bytes: 5, TempFiles: 1, TempBytes: 5, Revision: 4}) {
		t.Fatalf("Summary() = %+v, want one complete part", got)
	}
	stats := parser.Stats()
	if stats.Opened != 1 || stats.Begun != 1 || stats.Written != 1 || stats.Ended != 1 || stats.TempFiles != 1 {
		t.Fatalf("Stats() = %+v, want one session and one part", stats)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestNestedPartsAdvanceDepth(t *testing.T) {
	parser := newParser(t)
	openUpload(t, parser, "u1")
	beginPart(t, parser, "u1", "form", 2)
	nested, err := parser.BeginNested("u1", "form", "file", 2)
	if err != nil {
		t.Fatalf("BeginNested(u1, form, file): %v", err)
	}
	if nested != (impl.PartView{
		Upload: "u1", Name: "file", Parent: "form", Depth: 2, HeaderBytes: 2, State: impl.PartOpen, Revision: 3,
	}) {
		t.Fatalf("BeginNested = %+v, want the second depth", nested)
	}
	if _, err := parser.BeginNested("u1", "file", "deep", 2); !errors.Is(err, impl.ErrDepth) {
		t.Fatalf("BeginNested past the depth bound = %v, want ErrDepth", err)
	}
	if view, ok := parser.Part("u1", "file"); !ok || view.Parent != "form" || view.Depth != 2 {
		t.Fatalf("Part(u1, file) = %+v/%v, want the nested part", view, ok)
	}
	parts := parser.Parts("u1")
	if len(parts) != 2 || parts[0].Name != "form" || parts[1].Name != "file" {
		t.Fatalf("Parts(u1) = %+v, want the creation order", parts)
	}
	if view, ok := parser.Upload("u1"); !ok || view.Depth != 2 || view.Open != 2 {
		t.Fatalf("Upload(u1) = %+v/%v, want two open parts at depth two", view, ok)
	}
	if got := parser.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParseSessionCachesResult(t *testing.T) {
	parser := newParser(t)
	openUpload(t, parser, "u1")
	beginPart(t, parser, "u1", "a", 2)
	writePart(t, parser, "u1", "a", "abc")
	endPart(t, parser, "u1", "a")
	first, err := parser.Parse("u1")
	if err != nil {
		t.Fatalf("Parse(u1): %v", err)
	}
	if first != (impl.ParseResult{
		Upload: "u1", Parts: 1, Open: 0, Bytes: 3, Depth: 1, TempFiles: 1, TempBytes: 3, Cached: false, Scanned: 1, Revision: 4,
	}) {
		t.Fatalf("Parse(u1) = %+v, want the one-part result", first)
	}
	second, err := parser.Parse("u1")
	if err != nil {
		t.Fatalf("Parse(u1): %v", err)
	}
	if !second.Cached || second.Parts != 1 || second.Revision != 4 {
		t.Fatalf("repeated Parse(u1) = %+v, want the cached result", second)
	}
	if got := parser.LastParse(); got != second {
		t.Fatalf("LastParse() = %+v, want %+v", got, second)
	}
	if got := parser.Stats().Parsed; got != 2 {
		t.Fatalf("Stats().Parsed = %d, want 2", got)
	}
	if got := parser.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want read-only parses to leave it at 4", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCloseUploadFreezesSession(t *testing.T) {
	parser := newParser(t)
	openUpload(t, parser, "u1")
	beginPart(t, parser, "u1", "a", 2)
	writePart(t, parser, "u1", "a", "abc")
	endPart(t, parser, "u1", "a")
	closed, err := parser.CloseUpload("u1")
	if err != nil {
		t.Fatalf("CloseUpload(u1): %v", err)
	}
	if closed != (impl.CloseReport{Upload: "u1", Parts: 1, TempFiles: 1, TempBytes: 3, Revision: 5}) {
		t.Fatalf("CloseUpload(u1) = %+v, want the temporary file released", closed)
	}
	if view, ok := parser.Upload("u1"); !ok || view.State != impl.UploadClosed || view.Parts != 1 {
		t.Fatalf("Upload(u1) after the close = %+v/%v, want a closed session with its parts", view, ok)
	}
	if got := parser.Budget(); got.TempFiles != 0 || got.TempBytes != 0 {
		t.Fatalf("Budget() after the close = %+v, want the temporary budget released", got)
	}
	if _, err := parser.BeginPart("u1", "b", 2); !errors.Is(err, impl.ErrUploadClosed) {
		t.Fatalf("BeginPart after the close = %v, want ErrUploadClosed", err)
	}
	if _, err := parser.AbortUpload("u1"); !errors.Is(err, impl.ErrUploadClosed) {
		t.Fatalf("AbortUpload after the close = %v, want ErrUploadClosed", err)
	}
	if got := parser.LastClose(); got != closed {
		t.Fatalf("LastClose() = %+v, want %+v", got, closed)
	}
	if got := parser.Stats().Closed; got != 1 {
		t.Fatalf("Stats().Closed = %d, want 1", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedUploads(t *testing.T) {
	parser := newParser(t)
	if _, err := parser.OpenUpload(""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenUpload with an empty identifier = %v, want ErrArgument", err)
	}
	openUpload(t, parser, "u1")
	openUpload(t, parser, "u2")
	openUpload(t, parser, "u3")
	if _, err := parser.OpenUpload("u4"); !errors.Is(err, impl.ErrUploadLimit) {
		t.Fatalf("OpenUpload past the table = %v, want ErrUploadLimit", err)
	}
	if _, err := parser.OpenUpload("u1"); !errors.Is(err, impl.ErrDuplicateUpload) {
		t.Fatalf("repeated OpenUpload = %v, want ErrDuplicateUpload", err)
	}
	if view, ok := parser.Upload("ghost"); ok || view.Upload != "" {
		t.Fatalf("Upload(ghost) = %+v/%v, want an unknown upload", view, ok)
	}
	if got := parser.Parts("ghost"); len(got) != 0 {
		t.Fatalf("Parts(ghost) = %v, want none", got)
	}
	if got := parser.Stats().Rejected; got != 3 {
		t.Fatalf("Stats().Rejected = %d, want 3", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedParts(t *testing.T) {
	parser := newParser(t)
	openUpload(t, parser, "u1")
	if _, err := parser.BeginPart("u1", "", 4); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginPart with an empty name = %v, want ErrArgument", err)
	}
	if _, err := parser.BeginPart("u1", "a", 0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("BeginPart with zero header bytes = %v, want ErrArgument", err)
	}
	if _, err := parser.BeginPart("u1", "a", 9); !errors.Is(err, impl.ErrHeaderBytes) {
		t.Fatalf("BeginPart above the header bound = %v, want ErrHeaderBytes", err)
	}
	beginPart(t, parser, "u1", "a", 4)
	if _, err := parser.BeginPart("u1", "a", 4); !errors.Is(err, impl.ErrDuplicatePart) {
		t.Fatalf("repeated BeginPart = %v, want ErrDuplicatePart", err)
	}
	if _, err := parser.BeginPart("ghost", "b", 4); !errors.Is(err, impl.ErrUnknownUpload) {
		t.Fatalf("BeginPart for an unknown upload = %v, want ErrUnknownUpload", err)
	}
	if _, err := parser.WritePart("u1", "a", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("WritePart with an empty payload = %v, want ErrArgument", err)
	}
	if _, err := parser.WritePart("u1", "ghost", "x"); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("WritePart for an unknown part = %v, want ErrUnknownPart", err)
	}
	if _, err := parser.WritePart("u1", "a", "0123456789abcdefg"); !errors.Is(err, impl.ErrPartBytes) {
		t.Fatalf("WritePart above the part bound = %v, want ErrPartBytes", err)
	}
	if _, err := parser.BeginNested("u1", "ghost", "c", 2); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("BeginNested below an unknown parent = %v, want ErrUnknownPart", err)
	}
	if got := parser.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := parser.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedEndAndDrop(t *testing.T) {
	parser := newParser(t)
	openUpload(t, parser, "u1")
	beginPart(t, parser, "u1", "a", 2)
	writePart(t, parser, "u1", "a", "abc")
	if _, err := parser.EndPart("u1", "ghost"); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("EndPart for an unknown part = %v, want ErrUnknownPart", err)
	}
	if _, err := parser.DropPart("u1", "ghost"); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("DropPart for an unknown part = %v, want ErrUnknownPart", err)
	}
	if _, err := parser.DropPart("u1", "a"); !errors.Is(err, impl.ErrPartOpen) {
		t.Fatalf("DropPart on an open part = %v, want ErrPartOpen", err)
	}
	endPart(t, parser, "u1", "a")
	if _, err := parser.EndPart("u1", "a"); !errors.Is(err, impl.ErrPartClosed) {
		t.Fatalf("repeated EndPart = %v, want ErrPartClosed", err)
	}
	if _, err := parser.WritePart("u1", "a", "x"); !errors.Is(err, impl.ErrPartClosed) {
		t.Fatalf("WritePart on a complete part = %v, want ErrPartClosed", err)
	}
	if _, err := parser.DropPart("u1", "a"); err != nil {
		t.Fatalf("DropPart(u1, a): %v", err)
	}
	if _, err := parser.DropPart("u1", "a"); !errors.Is(err, impl.ErrUnknownPart) {
		t.Fatalf("repeated DropPart = %v, want ErrUnknownPart", err)
	}
	if got := parser.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := parser.Budget(); got.Parts != 0 || got.TempFiles != 0 {
		t.Fatalf("Budget() = %+v, want the part and its temporary file released", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPartAndHeaderBudgets(t *testing.T) {
	cfg := testParserConfig()
	cfg.MaxParts = 3
	parser := impl.NewMultipartBudgetParser(cfg)
	openUpload(t, parser, "u1")
	for _, name := range []string{"a", "b", "c"} {
		beginPart(t, parser, "u1", name, 8)
	}
	if _, err := parser.BeginPart("u1", "d", 8); !errors.Is(err, impl.ErrPartLimit) {
		t.Fatalf("BeginPart past the part table = %v, want ErrPartLimit", err)
	}
	writePart(t, parser, "u1", "a", "0123456789abcdef")
	if _, err := parser.WritePart("u1", "a", "x"); !errors.Is(err, impl.ErrPartBytes) {
		t.Fatalf("WritePart past the part bound = %v, want ErrPartBytes", err)
	}
	if got := parser.Summary().Parts; got != 3 {
		t.Fatalf("Summary().Parts = %d, want 3", got)
	}
	if got := parser.Stats().Rejected; got != 2 {
		t.Fatalf("Stats().Rejected = %d, want 2", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTempFileBudget(t *testing.T) {
	cfg := testParserConfig()
	cfg.MaxTempFiles = 2
	cfg.MaxTempBytes = 10
	parser := impl.NewMultipartBudgetParser(cfg)
	openUpload(t, parser, "u1")
	for _, name := range []string{"a", "b", "c"} {
		beginPart(t, parser, "u1", name, 2)
		writePart(t, parser, "u1", name, "wxyz")
	}
	endPart(t, parser, "u1", "a")
	endPart(t, parser, "u1", "b")
	if _, err := parser.EndPart("u1", "c"); !errors.Is(err, impl.ErrTempFiles) {
		t.Fatalf("EndPart past the temporary file bound = %v, want ErrTempFiles", err)
	}
	if view, ok := parser.Part("u1", "c"); !ok || view.State != impl.PartOpen {
		t.Fatalf("Part(u1, c) = %+v/%v, want it to stay open", view, ok)
	}
	if _, err := parser.DropPart("u1", "a"); err != nil {
		t.Fatalf("DropPart(u1, a): %v", err)
	}
	if _, err := parser.EndPart("u1", "c"); err != nil {
		t.Fatalf("EndPart after the drop: %v", err)
	}
	if got := parser.Budget(); got != (impl.BudgetView{Uploads: 1, Parts: 2, TempFiles: 2, TempBytes: 8}) {
		t.Fatalf("Budget() = %+v, want two temporary files over eight bytes", got)
	}
	if got := parser.Stats().Rejected; got != 1 {
		t.Fatalf("Stats().Rejected = %d, want 1", got)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsParts(t *testing.T) {
	source := newParser(t)
	openUpload(t, source, "u1")
	beginPart(t, source, "u1", "form", 2)
	if _, err := source.BeginNested("u1", "form", "file", 2); err != nil {
		t.Fatalf("BeginNested: %v", err)
	}
	writePart(t, source, "u1", "file", "abcd")
	endPart(t, source, "u1", "file")
	openUpload(t, source, "u2")
	beginPart(t, source, "u2", "b", 2)
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewMultipartBudgetParser(impl.Config{
		MaxUploads:     16,
		MaxParts:       64,
		MaxPartBytes:   256,
		MaxHeaderBytes: 64,
		MaxDepth:       8,
		MaxTempFiles:   32,
		MaxTempBytes:   1024,
		MaxScan:        8,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testParserConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	wantUploadNames(t, "Uploads() after restore", fresh.Uploads(), []string{"u1", "u2"})
	if view, ok := fresh.Upload("u1"); !ok || view != (impl.UploadView{
		Upload: "u1", Parts: 2, Open: 1, Depth: 2, Bytes: 4, TempFiles: 1, TempBytes: 4, State: impl.UploadOpen, Revision: 5,
	}) {
		t.Fatalf("Upload(u1) after restore = %+v/%v, want the nested part kept", view, ok)
	}
	if view, ok := fresh.Part("u1", "file"); !ok || view != (impl.PartView{
		Upload: "u1", Name: "file", Parent: "form", Depth: 2, HeaderBytes: 2, Bytes: 4, State: impl.PartComplete, Temp: true, Revision: 5,
	}) {
		t.Fatalf("Part(u1, file) after restore = %+v/%v, want the complete nested part", view, ok)
	}
	parsed, err := fresh.Parse("u1")
	if err != nil {
		t.Fatalf("Parse(u1) after restore: %v", err)
	}
	if parsed != (impl.ParseResult{
		Upload: "u1", Parts: 2, Open: 1, Bytes: 4, Depth: 2, TempFiles: 1, TempBytes: 4, Cached: false, Scanned: 2, Revision: 8,
	}) {
		t.Fatalf("Parse(u1) after restore = %+v, want the restored part tree", parsed)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	for index, payload := range [][]byte{nil, []byte("not-a-multipart-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrSnapshot", index, err)
		}
		if view, ok := fresh.Upload("u1"); !ok || view.Parts != 2 {
			t.Fatalf("Upload(u1) after rejected payload %d = %+v/%v, want it unchanged", index, view, ok)
		}
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 8", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRestoredParserContinuesParse(t *testing.T) {
	source := newParser(t)
	openUpload(t, source, "u1")
	beginPart(t, source, "u1", "a", 2)
	writePart(t, source, "u1", "a", "abc")
	endPart(t, source, "u1", "a")
	if _, err := source.Parse("u1"); err != nil {
		t.Fatalf("Parse(u1): %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	fresh := newParser(t)
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	restored, err := fresh.Parse("u1")
	if err != nil {
		t.Fatalf("Parse(u1) after restore: %v", err)
	}
	if !restored.Cached || restored.Parts != 1 || restored.Revision != 5 {
		t.Fatalf("Parse(u1) after restore = %+v, want the restored cached result", restored)
	}
	openUpload(t, fresh, "u2")
	beginPart(t, fresh, "u2", "b", 2)
	writePart(t, fresh, "u2", "b", "wxyz")
	endPart(t, fresh, "u2", "b")
	parsed, err := fresh.Parse("u2")
	if err != nil {
		t.Fatalf("Parse(u2): %v", err)
	}
	if parsed.Cached || parsed.Parts != 1 || parsed.Bytes != 4 || parsed.TempFiles != 1 || parsed.Revision != 9 {
		t.Fatalf("Parse(u2) = %+v, want a fresh result for the new session", parsed)
	}
	stats := fresh.Stats()
	if stats.Restores != 1 || stats.Opened != 2 || stats.Parsed != 2 || stats.Ended != 2 {
		t.Fatalf("Stats() = %+v, want the restored counters plus the new session", stats)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelUploadsOnDistinctSessions(t *testing.T) {
	parser := newParser(t)
	names := []string{"u0", "u1", "u2"}
	var wg sync.WaitGroup
	failures := make(chan error, len(names))
	for _, name := range names {
		wg.Add(1)
		go func(upload string) {
			defer wg.Done()
			if _, err := parser.OpenUpload(upload); err != nil {
				failures <- err
				return
			}
			if _, err := parser.BeginPart(upload, "a", 2); err != nil {
				failures <- err
				return
			}
			if _, err := parser.WritePart(upload, "a", "wxyz"); err != nil {
				failures <- err
				return
			}
			if _, err := parser.EndPart(upload, "a"); err != nil {
				failures <- err
			}
		}(name)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("parallel upload: %v", err)
	}
	for _, name := range names {
		view, ok := parser.Upload(name)
		if !ok || view.Parts != 1 || view.Bytes != 4 || view.TempFiles != 1 {
			t.Fatalf("Upload(%s) = %+v/%v, want one complete part", name, view, ok)
		}
	}
	if got := parser.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if got := parser.Budget(); got != (impl.BudgetView{Uploads: 3, Parts: 3, TempFiles: 3, TempBytes: 12}) {
		t.Fatalf("Budget() = %+v, want three sessions over twelve bytes", got)
	}
	stats := parser.Stats()
	if stats.Opened != 3 || stats.Begun != 3 || stats.Written != 3 || stats.Ended != 3 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three parallel sessions", stats)
	}
	if err := parser.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

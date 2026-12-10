package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-privileged-session-recording"
)

func testRecorderConfig() impl.Config {
	return impl.Config{
		MaxSessions:        4,
		MaxSegments:        16,
		MaxSessionSegments: 6,
		MaxSegmentBytes:    64,
		RetainSegments:     2,
		MaxScan:            32,
	}
}

func newRecorder(t *testing.T) *impl.PrivilegedSessionRecorder {
	t.Helper()
	return impl.NewPrivilegedSessionRecorder(testRecorderConfig())
}

func mustOpen(t *testing.T, recorder *impl.PrivilegedSessionRecorder, session, actor string) impl.SessionView {
	t.Helper()
	view, err := recorder.OpenSession(session, actor)
	if err != nil {
		t.Fatalf("OpenSession(%s, %s): %v", session, actor, err)
	}
	return view
}

func mustAppend(t *testing.T, recorder *impl.PrivilegedSessionRecorder, session, payload string) impl.AppendReceipt {
	t.Helper()
	receipt, err := recorder.AppendSegment(session, []byte(payload))
	if err != nil {
		t.Fatalf("AppendSegment(%s, %q): %v", session, payload, err)
	}
	checkScan(t, receipt.Scanned, recorder.Config().MaxScan)
	return receipt
}

func mustSeal(t *testing.T, recorder *impl.PrivilegedSessionRecorder, session string) impl.SealReport {
	t.Helper()
	report, err := recorder.Seal(session)
	if err != nil {
		t.Fatalf("Seal(%s): %v", session, err)
	}
	checkScan(t, report.Scanned, recorder.Config().MaxScan)
	return report
}

func mustRedact(t *testing.T, recorder *impl.PrivilegedSessionRecorder, session string, ordinal int, field string) impl.RedactReceipt {
	t.Helper()
	receipt, err := recorder.Redact(session, ordinal, field)
	if err != nil {
		t.Fatalf("Redact(%s, %d, %q): %v", session, ordinal, field, err)
	}
	checkScan(t, receipt.Scanned, recorder.Config().MaxScan)
	return receipt
}

func checkScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func wantStrings(t *testing.T, what string, got, want []string) {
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

func TestNewRecorderReportsEmptyState(t *testing.T) {
	recorder := impl.NewPrivilegedSessionRecorder(testRecorderConfig())
	if got := recorder.Config(); got != testRecorderConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testRecorderConfig())
	}
	if got := recorder.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := recorder.SessionCount(); got != 0 {
		t.Fatalf("SessionCount() = %d, want 0", got)
	}
	if got := recorder.Sessions(); len(got) != 0 {
		t.Fatalf("Sessions() = %v, want none", got)
	}
	if view, ok := recorder.Session("s1"); ok || view.Session != "" {
		t.Fatalf("Session(s1) = %+v/%v, want no session", view, ok)
	}
	if view, ok := recorder.Segment("s1", 1); ok || view.Ordinal != 0 {
		t.Fatalf("Segment(s1, 1) = %+v/%v, want no segment", view, ok)
	}
	if got := recorder.Segments("s1"); len(got) != 0 {
		t.Fatalf("Segments(s1) = %+v, want none", got)
	}
	if got := recorder.SegmentCount("s1"); got != 0 {
		t.Fatalf("SegmentCount(s1) = %d, want 0", got)
	}
	if got := recorder.PlaybackIndex("s1"); len(got) != 0 {
		t.Fatalf("PlaybackIndex(s1) = %+v, want none", got)
	}
	if got := recorder.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := recorder.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := recorder.LastAppend(); got != (impl.AppendReceipt{}) {
		t.Fatalf("LastAppend() = %+v, want zero", got)
	}
	if got := recorder.LastSeal(); got != (impl.SealReport{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if got := recorder.LastRedact(); got != (impl.RedactReceipt{}) {
		t.Fatalf("LastRedact() = %+v, want zero", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate() on an empty recorder: %v", err)
	}
}

func TestConfigureBoundsAndReconfigure(t *testing.T) {
	recorder := newRecorder(t)
	mustOpen(t, recorder, "s1", "alice")
	mustAppend(t, recorder, "s1", "one")
	mustAppend(t, recorder, "s1", "two")
	mustAppend(t, recorder, "s1", "three")
	mustOpen(t, recorder, "s2", "bob")
	original := recorder.Config()
	for _, cfg := range []impl.Config{
		{},
		{MaxSessions: -1, MaxSegments: 16, MaxSessionSegments: 6, MaxSegmentBytes: 64, RetainSegments: 2, MaxScan: 32},
		{MaxSessions: 4, MaxSegments: 16, MaxSessionSegments: 6, MaxSegmentBytes: 64, RetainSegments: 2, MaxScan: 0},
		{MaxSessions: 4, MaxSegments: 16, MaxSessionSegments: 6, MaxSegmentBytes: 64, RetainSegments: 0, MaxScan: 32},
		{MaxSessions: 4, MaxSegments: 16, MaxSessionSegments: 6, MaxSegmentBytes: 64, RetainSegments: 7, MaxScan: 32},
		{MaxSessions: 1, MaxSegments: 16, MaxSessionSegments: 6, MaxSegmentBytes: 64, RetainSegments: 2, MaxScan: 32},
		{MaxSessions: 4, MaxSegments: 2, MaxSessionSegments: 6, MaxSegmentBytes: 64, RetainSegments: 2, MaxScan: 32},
		{MaxSessions: 4, MaxSegments: 16, MaxSessionSegments: 2, MaxSegmentBytes: 64, RetainSegments: 2, MaxScan: 32},
	} {
		if err := recorder.Configure(cfg); !errors.Is(err, impl.ErrConfig) {
			t.Fatalf("Configure(%+v) = %v, want ErrConfig", cfg, err)
		}
	}
	if got := recorder.Config(); got != original {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, original)
	}
	wider := impl.Config{
		MaxSessions:        6,
		MaxSegments:        24,
		MaxSessionSegments: 8,
		MaxSegmentBytes:    128,
		RetainSegments:     3,
		MaxScan:            48,
	}
	if err := recorder.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	if got := recorder.Config(); got != wider {
		t.Fatalf("Config() = %+v, want %+v", got, wider)
	}
	mustAppend(t, recorder, "s1", "four")
	if got := recorder.SegmentCount("s1"); got != 4 {
		t.Fatalf("SegmentCount(s1) = %d, want 4", got)
	}
	stats := recorder.Stats()
	if stats.SessionsOpened != 2 || stats.Appends != 4 || stats.Rejected != 8 {
		t.Fatalf("Stats() = %+v, want two sessions, four appends and eight rejections", stats)
	}
	if got := recorder.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestOpenSessionReportsViews(t *testing.T) {
	recorder := newRecorder(t)
	first := mustOpen(t, recorder, "s1", "alice")
	if first != (impl.SessionView{Session: "s1", Actor: "alice", State: "open", Revision: 1}) {
		t.Fatalf("OpenSession(s1) = %+v, want an open session at revision 1", first)
	}
	mustOpen(t, recorder, "s2", "bob")
	wantStrings(t, "Sessions()", recorder.Sessions(), []string{"s1", "s2"})
	if got := recorder.SessionCount(); got != 2 {
		t.Fatalf("SessionCount() = %d, want 2", got)
	}
	if view, ok := recorder.Session("s1"); !ok || view.Actor != "alice" || view.State != "open" {
		t.Fatalf("Session(s1) = %+v/%v, want the open session", view, ok)
	}
	stats := recorder.Stats()
	if stats.SessionsOpened != 2 || stats.Sessions != 2 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want two sessions", stats)
	}
	if got := recorder.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestAppendSegmentBuildsChain(t *testing.T) {
	recorder := newRecorder(t)
	mustOpen(t, recorder, "s1", "alice")
	first := mustAppend(t, recorder, "s1", "alpha-payload")
	if first.Ordinal != 1 || first.Length != 13 || first.Segments != 1 || first.Bytes != 13 || first.Revision != 2 {
		t.Fatalf("AppendSegment(alpha) = %+v, want the first segment at revision 2", first)
	}
	mustAppend(t, recorder, "s1", "beta-paylo")
	third := mustAppend(t, recorder, "s1", "gamma-lg")
	if third.Ordinal != 3 || third.Length != 8 || third.Segments != 3 || third.Bytes != 31 || third.Revision != 4 {
		t.Fatalf("AppendSegment(gamma) = %+v, want the third segment at revision 4", third)
	}
	if got := recorder.LastAppend(); got != third {
		t.Fatalf("LastAppend() = %+v, want %+v", got, third)
	}
	if view, ok := recorder.Segment("s1", 2); !ok || view.Length != 10 || view.Redacted || view.Sealed {
		t.Fatalf("Segment(s1, 2) = %+v/%v, want the second segment", view, ok)
	}
	if got := recorder.Segments("s1"); len(got) != 3 {
		t.Fatalf("Segments(s1) = %+v, want three segments", got)
	}
	if got := recorder.SegmentCount("s1"); got != 3 {
		t.Fatalf("SegmentCount(s1) = %d, want 3", got)
	}
	if view, ok := recorder.Session("s1"); !ok || view.Segments != 3 || view.Bytes != 31 || view.Redacted != 0 {
		t.Fatalf("Session(s1) = %+v/%v, want three segments and 31 bytes", view, ok)
	}
	if _, err := recorder.Playback("s1", 1); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("Playback before the seal = %v, want ErrNotSealed", err)
	}
	stats := recorder.Stats()
	if stats.Appends != 3 || stats.Segments != 3 || stats.Bytes != 31 {
		t.Fatalf("Stats() = %+v, want three segments and 31 bytes", stats)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRedactSegmentShrinksPayload(t *testing.T) {
	recorder := newRecorder(t)
	mustOpen(t, recorder, "s1", "alice")
	mustAppend(t, recorder, "s1", "cmd=run password=hunter2")
	mustAppend(t, recorder, "s1", "cmd=whoami")
	mustAppend(t, recorder, "s1", "cmd=exit")
	receipt := mustRedact(t, recorder, "s1", 1, "password=hunter2")
	if receipt.Ordinal != 1 || receipt.Removed != 16 || receipt.Segments != 3 || receipt.Redacted != 1 || receipt.Revision != 5 {
		t.Fatalf("Redact(segment 1) = %+v, want sixteen bytes removed at revision 5", receipt)
	}
	if got := recorder.LastRedact(); got != receipt {
		t.Fatalf("LastRedact() = %+v, want %+v", got, receipt)
	}
	if view, ok := recorder.Segment("s1", 1); !ok || !view.Redacted || view.Length != 8 {
		t.Fatalf("Segment(s1, 1) = %+v/%v, want the redacted segment at eight bytes", view, ok)
	}
	if view, ok := recorder.Session("s1"); !ok || view.Bytes != 26 || view.Redacted != 1 {
		t.Fatalf("Session(s1) = %+v/%v, want 26 bytes and one redaction", view, ok)
	}
	if got := recorder.SegmentCount("s1"); got != 3 {
		t.Fatalf("SegmentCount(s1) = %d, want 3", got)
	}
	stats := recorder.Stats()
	if stats.Redacts != 1 || stats.Bytes != 26 {
		t.Fatalf("Stats() = %+v, want one redaction over 26 bytes", stats)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealAndPlayback(t *testing.T) {
	recorder := newRecorder(t)
	mustOpen(t, recorder, "s1", "alice")
	mustAppend(t, recorder, "s1", "alpha")
	mustAppend(t, recorder, "s1", "beta")
	report := mustSeal(t, recorder, "s1")
	if report.Segments != 2 || report.Bytes != 9 || report.Redacted != 0 || report.Revision != 4 {
		t.Fatalf("Seal(s1) = %+v, want two segments over nine bytes at revision 4", report)
	}
	if got := recorder.LastSeal(); got != report {
		t.Fatalf("LastSeal() = %+v, want %+v", got, report)
	}
	if view, ok := recorder.Session("s1"); !ok || view.State != "sealed" || view.Revision != 4 {
		t.Fatalf("Session(s1) = %+v/%v, want the sealed session", view, ok)
	}
	if _, err := recorder.Seal("s1"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("repeated Seal = %v, want ErrSealed", err)
	}
	payload, err := recorder.Playback("s1", 1)
	if err != nil {
		t.Fatalf("Playback(s1, 1): %v", err)
	}
	if string(payload) != "alpha" {
		t.Fatalf("Playback(s1, 1) = %q, want alpha", payload)
	}
	if _, err := recorder.Playback("s1", 3); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("Playback of an absent segment = %v, want ErrSegmentNotFound", err)
	}
	index := recorder.PlaybackIndex("s1")
	if len(index) != 2 || index[0].Ordinal != 1 || index[1].Ordinal != 2 || !index[0].Sealed {
		t.Fatalf("PlaybackIndex(s1) = %+v, want both sealed segments", index)
	}
	if got := recorder.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want playback to leave it at 4", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestVerifyChainReportsConsistency(t *testing.T) {
	recorder := newRecorder(t)
	mustOpen(t, recorder, "s1", "alice")
	mustAppend(t, recorder, "s1", "alpha")
	mustAppend(t, recorder, "s1", "beta")
	if _, err := recorder.VerifyChain("s1"); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("VerifyChain before the seal = %v, want ErrNotSealed", err)
	}
	mustSeal(t, recorder, "s1")
	report, err := recorder.VerifyChain("s1")
	if err != nil {
		t.Fatalf("VerifyChain(s1): %v", err)
	}
	checkScan(t, report.Scanned, recorder.Config().MaxScan)
	report.Scanned = 0
	if report != (impl.VerifyReport{Session: "s1", Segments: 2, Redacted: 0, ChainOK: true, Revision: 4}) {
		t.Fatalf("VerifyChain(s1) = %+v, want a consistent chain at revision 4", report)
	}
	if got := recorder.Stats().Verifies; got != 1 {
		t.Fatalf("Stats().Verifies = %d, want 1", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPlaybackIndexReflectsRedaction(t *testing.T) {
	recorder := newRecorder(t)
	mustOpen(t, recorder, "s1", "alice")
	mustAppend(t, recorder, "s1", "cmd=one password=hunter2")
	mustAppend(t, recorder, "s1", "cmd=two")
	mustAppend(t, recorder, "s1", "cmd=three")
	mustRedact(t, recorder, "s1", 1, "password=hunter2")
	mustSeal(t, recorder, "s1")
	index := recorder.PlaybackIndex("s1")
	if len(index) != 3 {
		t.Fatalf("PlaybackIndex(s1) = %+v, want three segments", index)
	}
	wantLengths := []int{8, 7, 9}
	wantRedacted := []bool{true, false, false}
	for i, view := range index {
		if view.Ordinal != i+1 || view.Length != wantLengths[i] || view.Redacted != wantRedacted[i] || !view.Sealed {
			t.Fatalf("PlaybackIndex(s1)[%d] = %+v, want ordinal %d, length %d, redacted %v", i, view, i+1, wantLengths[i], wantRedacted[i])
		}
	}
	payload, err := recorder.Playback("s1", 1)
	if err != nil {
		t.Fatalf("Playback(s1, 1): %v", err)
	}
	if string(payload) != "cmd=one " {
		t.Fatalf("Playback(s1, 1) = %q, want the redacted prefix", payload)
	}
	for _, b := range payload {
		if b == 'h' {
			t.Fatalf("Playback(s1, 1) = %q, want the sensitive field removed", payload)
		}
	}
	if view, ok := recorder.Session("s1"); !ok || view.Segments != 3 || view.Redacted != 1 || view.Bytes != 24 || view.State != "sealed" {
		t.Fatalf("Session(s1) = %+v/%v, want three segments over 24 bytes", view, ok)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadAppendsAndSeals(t *testing.T) {
	recorder := newRecorder(t)
	if _, err := recorder.OpenSession("", "alice"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenSession with an empty identifier = %v, want ErrArgument", err)
	}
	if _, err := recorder.OpenSession("s1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("OpenSession with an empty actor = %v, want ErrArgument", err)
	}
	mustOpen(t, recorder, "s1", "alice")
	if _, err := recorder.OpenSession("s1", "bob"); !errors.Is(err, impl.ErrDuplicateSession) {
		t.Fatalf("repeated OpenSession = %v, want ErrDuplicateSession", err)
	}
	if _, err := recorder.AppendSegment("ghost", []byte("x")); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("AppendSegment to an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := recorder.AppendSegment("s1", nil); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("AppendSegment with an empty payload = %v, want ErrArgument", err)
	}
	large := make([]byte, testRecorderConfig().MaxSegmentBytes+1)
	if _, err := recorder.AppendSegment("s1", large); !errors.Is(err, impl.ErrSegmentTooLarge) {
		t.Fatalf("AppendSegment past the size bound = %v, want ErrSegmentTooLarge", err)
	}
	if _, err := recorder.Seal("ghost"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Seal of an unknown session = %v, want ErrUnknownSession", err)
	}
	mustOpen(t, recorder, "s2", "bob")
	if _, err := recorder.Seal("s2"); !errors.Is(err, impl.ErrNoSegments) {
		t.Fatalf("Seal of an empty session = %v, want ErrNoSegments", err)
	}
	mustAppend(t, recorder, "s1", "one")
	mustSeal(t, recorder, "s1")
	if _, err := recorder.AppendSegment("s1", []byte("two")); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("AppendSegment after the seal = %v, want ErrSealed", err)
	}
	if got := recorder.Stats().Rejected; got != 9 {
		t.Fatalf("Stats().Rejected = %d, want 9", got)
	}
	if got := recorder.SegmentCount("s1"); got != 1 {
		t.Fatalf("SegmentCount(s1) = %d, want the accepted segment unchanged", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadRedactions(t *testing.T) {
	recorder := newRecorder(t)
	mustOpen(t, recorder, "s1", "alice")
	mustAppend(t, recorder, "s1", "cmd=secret-value")
	mustSeal(t, recorder, "s1")
	mustOpen(t, recorder, "s2", "bob")
	mustAppend(t, recorder, "s2", "cmd=secret-value")
	if _, err := recorder.Redact("ghost", 1, "secret-value"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Redact on an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := recorder.Redact("s2", 9, "secret-value"); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("Redact of an absent segment = %v, want ErrSegmentNotFound", err)
	}
	if _, err := recorder.Redact("s2", 1, ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Redact with an empty field = %v, want ErrArgument", err)
	}
	if _, err := recorder.Redact("s2", 1, "absent-value"); !errors.Is(err, impl.ErrFieldNotFound) {
		t.Fatalf("Redact of an absent field = %v, want ErrFieldNotFound", err)
	}
	mustRedact(t, recorder, "s2", 1, "secret-value")
	if _, err := recorder.Redact("s2", 1, "secret-value"); !errors.Is(err, impl.ErrAlreadyRedacted) {
		t.Fatalf("repeated Redact = %v, want ErrAlreadyRedacted", err)
	}
	if _, err := recorder.Redact("s1", 1, "secret-value"); !errors.Is(err, impl.ErrSealed) {
		t.Fatalf("Redact after the seal = %v, want ErrSealed", err)
	}
	if got := recorder.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if got := recorder.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectBadPlaybackVerifyAndCompact(t *testing.T) {
	recorder := newRecorder(t)
	mustOpen(t, recorder, "s1", "alice")
	mustAppend(t, recorder, "s1", "one")
	if _, err := recorder.Playback("ghost", 1); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Playback on an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := recorder.Playback("s1", 1); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("Playback before the seal = %v, want ErrNotSealed", err)
	}
	if _, err := recorder.VerifyChain("ghost"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("VerifyChain on an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := recorder.VerifyChain("s1"); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("VerifyChain before the seal = %v, want ErrNotSealed", err)
	}
	if _, err := recorder.Compact("ghost"); !errors.Is(err, impl.ErrUnknownSession) {
		t.Fatalf("Compact on an unknown session = %v, want ErrUnknownSession", err)
	}
	if _, err := recorder.Compact("s1"); !errors.Is(err, impl.ErrNotSealed) {
		t.Fatalf("Compact before the seal = %v, want ErrNotSealed", err)
	}
	if got := recorder.Stats().Rejected; got != 6 {
		t.Fatalf("Stats().Rejected = %d, want 6", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSessionSegmentAndRetentionQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxSessions:        2,
		MaxSegments:        6,
		MaxSessionSegments: 4,
		MaxSegmentBytes:    64,
		RetainSegments:     2,
		MaxScan:            32,
	}
	recorder := impl.NewPrivilegedSessionRecorder(cfg)
	mustOpen(t, recorder, "s1", "alice")
	mustOpen(t, recorder, "s2", "bob")
	if _, err := recorder.OpenSession("s3", "carol"); !errors.Is(err, impl.ErrSessionLimit) {
		t.Fatalf("OpenSession past the session budget = %v, want ErrSessionLimit", err)
	}
	for i := 0; i < 4; i++ {
		mustAppend(t, recorder, "s1", "alpha")
	}
	if _, err := recorder.AppendSegment("s1", []byte("alpha")); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("AppendSegment past the per-session budget = %v, want ErrSegmentLimit", err)
	}
	mustAppend(t, recorder, "s2", "beta")
	mustAppend(t, recorder, "s2", "beta")
	if _, err := recorder.AppendSegment("s2", []byte("beta")); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("AppendSegment past the total budget = %v, want ErrSegmentLimit", err)
	}
	mustSeal(t, recorder, "s1")
	report, err := recorder.Compact("s1")
	if err != nil {
		t.Fatalf("Compact(s1): %v", err)
	}
	checkScan(t, report.Scanned, cfg.MaxScan)
	report.Scanned = 0
	if report != (impl.CompactReport{Session: "s1", Evicted: 2, Remaining: 2, Bytes: 10, Revision: 10}) {
		t.Fatalf("Compact(s1) = %+v, want two evictions at revision 10", report)
	}
	tightSessions := cfg
	tightSessions.MaxSessions = 1
	if err := recorder.Configure(tightSessions); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the session count = %v, want ErrConfig", err)
	}
	tightSegments := cfg
	tightSegments.MaxSegments = 3
	if err := recorder.Configure(tightSegments); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure below the segment count = %v, want ErrConfig", err)
	}
	wider := cfg
	wider.MaxSegments = 8
	if err := recorder.Configure(wider); err != nil {
		t.Fatalf("Configure(%+v): %v", wider, err)
	}
	mustAppend(t, recorder, "s2", "beta")
	mustAppend(t, recorder, "s2", "beta")
	if _, err := recorder.AppendSegment("s2", []byte("beta")); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("AppendSegment past the refilled per-session budget = %v, want ErrSegmentLimit", err)
	}
	if got := recorder.SegmentCount("s1"); got != 2 {
		t.Fatalf("SegmentCount(s1) = %d, want 2 after the compaction", got)
	}
	if got := recorder.SegmentCount("s2"); got != 4 {
		t.Fatalf("SegmentCount(s2) = %d, want 4", got)
	}
	if got := recorder.Summary(); got != (impl.Summary{
		Sessions: 2, Segments: 6, Bytes: 26, Sealed: 1, RedactedSegments: 0, Revision: 12,
	}) {
		t.Fatalf("Summary() = %+v, want two sessions over six segments", got)
	}
	stats := recorder.Stats()
	if stats.Rejected != 6 || stats.Compactions != 1 || stats.Seals != 1 || stats.Appends != 8 {
		t.Fatalf("Stats() = %+v, want six rejections over eight appends", stats)
	}
	if got := recorder.Generation(); got != 12 {
		t.Fatalf("Generation() = %d, want 12", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCompactBudgetAndTotals(t *testing.T) {
	cfg := impl.Config{
		MaxSessions:        3,
		MaxSegments:        12,
		MaxSessionSegments: 6,
		MaxSegmentBytes:    64,
		RetainSegments:     2,
		MaxScan:            32,
	}
	recorder := impl.NewPrivilegedSessionRecorder(cfg)
	mustOpen(t, recorder, "s1", "alice")
	mustOpen(t, recorder, "s2", "bob")
	payloads := []string{"aaaa", "bb", "cccccc", "d"}
	for _, payload := range payloads {
		mustAppend(t, recorder, "s1", payload)
	}
	for _, payload := range payloads {
		mustAppend(t, recorder, "s2", payload)
	}
	mustSeal(t, recorder, "s1")
	mustSeal(t, recorder, "s2")
	first, err := recorder.Compact("s1")
	if err != nil {
		t.Fatalf("Compact(s1): %v", err)
	}
	checkScan(t, first.Scanned, cfg.MaxScan)
	first.Scanned = 0
	if first != (impl.CompactReport{Session: "s1", Evicted: 2, Remaining: 2, Bytes: 7, Revision: 13}) {
		t.Fatalf("Compact(s1) = %+v, want the two oldest segments evicted at revision 13", first)
	}
	second, err := recorder.Compact("s2")
	if err != nil {
		t.Fatalf("Compact(s2): %v", err)
	}
	checkScan(t, second.Scanned, cfg.MaxScan)
	second.Scanned = 0
	if second != (impl.CompactReport{Session: "s2", Evicted: 2, Remaining: 2, Bytes: 7, Revision: 14}) {
		t.Fatalf("Compact(s2) = %+v, want the two oldest segments evicted at revision 14", second)
	}
	if got := recorder.Summary(); got != (impl.Summary{
		Sessions: 2, Segments: 4, Bytes: 14, Sealed: 2, RedactedSegments: 0, Revision: 14,
	}) {
		t.Fatalf("Summary() = %+v, want two sealed sessions over four segments", got)
	}
	if got := recorder.SegmentCount("s1"); got != 2 {
		t.Fatalf("SegmentCount(s1) = %d, want 2", got)
	}
	again, err := recorder.Compact("s1")
	if err != nil {
		t.Fatalf("repeated Compact(s1): %v", err)
	}
	again.Scanned = 0
	if again != (impl.CompactReport{Session: "s1", Evicted: 0, Remaining: 2, Bytes: 7, Revision: 14}) {
		t.Fatalf("repeated Compact(s1) = %+v, want no change at revision 14", again)
	}
	stats := recorder.Stats()
	if stats.Compactions != 3 || stats.Seals != 2 || stats.Appends != 8 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want three compactions over eight appends", stats)
	}
	if got := recorder.Generation(); got != 14 {
		t.Fatalf("Generation() = %d, want 14", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestCheckpointRoundTripKeepsRecorder(t *testing.T) {
	source := newRecorder(t)
	mustOpen(t, source, "a", "alice")
	mustAppend(t, source, "a", "alpha")
	mustAppend(t, source, "a", "beta")
	mustOpen(t, source, "b", "bob")
	mustAppend(t, source, "b", "one")
	mustAppend(t, source, "b", "two")
	mustAppend(t, source, "b", "three")
	mustSeal(t, source, "b")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewPrivilegedSessionRecorder(impl.Config{
		MaxSessions:        8,
		MaxSegments:        32,
		MaxSessionSegments: 8,
		MaxSegmentBytes:    128,
		RetainSegments:     3,
		MaxScan:            48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testRecorderConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds %+v", got, testRecorderConfig())
	}
	if got := fresh.Generation(); got != 8 {
		t.Fatalf("Generation() after restore = %d, want 8", got)
	}
	if got := fresh.SessionCount(); got != 2 {
		t.Fatalf("SessionCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.Session("a"); !ok || view.State != "open" || view.Segments != 2 || view.Bytes != 9 {
		t.Fatalf("Session(a) after restore = %+v/%v, want the open session", view, ok)
	}
	if view, ok := fresh.Session("b"); !ok || view.State != "sealed" || view.Segments != 3 || view.Bytes != 11 {
		t.Fatalf("Session(b) after restore = %+v/%v, want the sealed session", view, ok)
	}
	wantStrings(t, "Sessions() after restore", fresh.Sessions(), []string{"a", "b"})
	index := fresh.PlaybackIndex("b")
	if len(index) != 3 || index[0].Ordinal != 1 || index[2].Ordinal != 3 {
		t.Fatalf("PlaybackIndex(b) after restore = %+v, want three segments", index)
	}
	payload, err := fresh.Playback("b", 1)
	if err != nil {
		t.Fatalf("Playback(b, 1) after restore: %v", err)
	}
	if string(payload) != "one" {
		t.Fatalf("Playback(b, 1) after restore = %q, want one", payload)
	}
	report, err := fresh.VerifyChain("b")
	if err != nil {
		t.Fatalf("VerifyChain(b) after restore: %v", err)
	}
	if !report.ChainOK || report.Segments != 3 {
		t.Fatalf("VerifyChain(b) after restore = %+v, want a consistent chain", report)
	}
	if got := fresh.Summary(); got != (impl.Summary{
		Sessions: 2, Segments: 5, Bytes: 20, Sealed: 1, RedactedSegments: 0, Revision: 8,
	}) {
		t.Fatalf("Summary() after restore = %+v, want the snapshot shape", got)
	}
	mustAppend(t, fresh, "a", "gamma")
	sealed := mustSeal(t, fresh, "a")
	if sealed.Segments != 3 || sealed.Bytes != 14 {
		t.Fatalf("Seal(a) after restore = %+v, want three segments over fourteen bytes", sealed)
	}
	gamma, err := fresh.Playback("a", 3)
	if err != nil {
		t.Fatalf("Playback(a, 3) after restore: %v", err)
	}
	if string(gamma) != "gamma" {
		t.Fatalf("Playback(a, 3) after restore = %q, want gamma", gamma)
	}
	for i, malformed := range [][]byte{nil, []byte("not-a-recording-snapshot"), data[:len(data)/2]} {
		if err := fresh.Restore(malformed); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(malformed), err)
		}
		if view, ok := fresh.Session("a"); !ok || view.State != "sealed" || view.Segments != 3 {
			t.Fatalf("Session(a) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestConcurrentRecordingsOnDistinctSessions(t *testing.T) {
	cfg := testRecorderConfig()
	cfg.MaxSessions = 4
	cfg.MaxSegments = 12
	recorder := impl.NewPrivilegedSessionRecorder(cfg)
	sessions := []string{"s0", "s1", "s2", "s3"}
	var wg sync.WaitGroup
	failures := make(chan error, len(sessions))
	for _, session := range sessions {
		wg.Add(1)
		go func(session string) {
			defer wg.Done()
			if _, err := recorder.OpenSession(session, "actor-"+session); err != nil {
				failures <- err
				return
			}
			if _, err := recorder.AppendSegment(session, []byte("first-"+session)); err != nil {
				failures <- err
				return
			}
			if _, err := recorder.AppendSegment(session, []byte("second-"+session)); err != nil {
				failures <- err
				return
			}
			if _, err := recorder.Seal(session); err != nil {
				failures <- err
			}
		}(session)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("recording: %v", err)
	}
	if got := recorder.Summary(); got != (impl.Summary{
		Sessions: 4, Segments: 8, Bytes: 68, Sealed: 4, RedactedSegments: 0, Revision: 16,
	}) {
		t.Fatalf("Summary() = %+v, want four sealed sessions over eight segments", got)
	}
	for _, session := range sessions {
		report, err := recorder.VerifyChain(session)
		if err != nil {
			t.Fatalf("VerifyChain(%s): %v", session, err)
		}
		if !report.ChainOK || report.Segments != 2 {
			t.Fatalf("VerifyChain(%s) = %+v, want a consistent two-segment chain", session, report)
		}
		if got := recorder.SegmentCount(session); got != 2 {
			t.Fatalf("SegmentCount(%s) = %d, want 2", session, got)
		}
	}
	stats := recorder.Stats()
	if stats.SessionsOpened != 4 || stats.Appends != 8 || stats.Seals != 4 || stats.Rejected != 0 {
		t.Fatalf("Stats() = %+v, want four sessions over eight appends", stats)
	}
	if got := recorder.Generation(); got != 16 {
		t.Fatalf("Generation() = %d, want 16", got)
	}
	if err := recorder.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

package task

import (
	"errors"
	"testing"

	impl "gsb/batch68-go-safety-net-03"
)

func newSmtpGuard() *impl.SmtpDataTerminationGuard {
	return impl.NewSmtpDataTerminationGuard(impl.Limits{
		MaxLineBytes:    80,
		MaxMessageBytes: 200,
		MaxRecipients:   3,
		MaxDrainBytes:   100,
	})
}

func beginData(t *testing.T, guard *impl.SmtpDataTerminationGuard) {
	t.Helper()
	if err := guard.AddRecipient(); err != nil {
		t.Fatalf("add recipient: %v", err)
	}
	if err := guard.BeginData(); err != nil {
		t.Fatalf("begin data: %v", err)
	}
	if got := guard.Phase(); got != impl.PhaseData {
		t.Fatalf("phase = %v, want data", got)
	}
}

func beginChunked(t *testing.T, guard *impl.SmtpDataTerminationGuard) {
	t.Helper()
	if err := guard.AddRecipient(); err != nil {
		t.Fatalf("add recipient: %v", err)
	}
	if err := guard.BeginChunked(); err != nil {
		t.Fatalf("begin chunked: %v", err)
	}
	if got := guard.Phase(); got != impl.PhaseChunked {
		t.Fatalf("phase = %v, want chunked", got)
	}
}

func TestBeginDataEntersDataPhase(t *testing.T) {
	guard := newSmtpGuard()
	if err := guard.AddRecipient(); err != nil {
		t.Fatalf("add recipient: %v", err)
	}
	if err := guard.BeginData(); err != nil {
		t.Fatalf("begin data: %v", err)
	}
	if got := guard.Phase(); got != impl.PhaseData {
		t.Fatalf("phase = %v, want data", got)
	}
}

func TestBeginDataTwiceRejected(t *testing.T) {
	guard := newSmtpGuard()
	if err := guard.AddRecipient(); err != nil {
		t.Fatalf("add recipient: %v", err)
	}
	if err := guard.BeginData(); err != nil {
		t.Fatalf("begin data: %v", err)
	}
	err := guard.BeginData()
	if !errors.Is(err, impl.ErrTransactionActive) {
		t.Fatalf("second begin err = %v, want ErrTransactionActive", err)
	}
}

func TestAddRecipientLimit(t *testing.T) {
	guard := newSmtpGuard()
	for i := 0; i < 3; i++ {
		if err := guard.AddRecipient(); err != nil {
			t.Fatalf("recipient %d: %v", i, err)
		}
	}
	err := guard.AddRecipient()
	if !errors.Is(err, impl.ErrRecipientLimit) {
		t.Fatalf("fourth recipient err = %v, want ErrRecipientLimit", err)
	}
}

func TestSimpleMessageAccepted(t *testing.T) {
	guard := newSmtpGuard()
	beginData(t, guard)
	if action, err := guard.FeedLine([]byte("hello\r\n")); err != nil || action != impl.ActionContinue {
		t.Fatalf("feed hello = %v, %v", action, err)
	}
	if action, err := guard.FeedLine([]byte(".\r\n")); err != nil || action != impl.ActionTerminated {
		t.Fatalf("feed terminator = %v, %v", action, err)
	}
	if got := string(guard.Content()); got != "hello\r\n" {
		t.Fatalf("content = %q, want hello line", got)
	}
	result, err := guard.FinishTransaction()
	if err != nil {
		t.Fatalf("finish transaction: %v", err)
	}
	if !result.Accepted || result.MessageBytes != 7 || result.Recipients != 1 {
		t.Fatalf("result = %+v, want accepted with 7 bytes and one recipient", result)
	}
	if got := guard.Phase(); got != impl.PhaseCommand {
		t.Fatalf("phase = %v, want command", got)
	}
}

func TestDotTransparencyRemovesOneDot(t *testing.T) {
	guard := newSmtpGuard()
	beginData(t, guard)
	if _, err := guard.FeedLine([]byte("..leading\r\n")); err != nil {
		t.Fatalf("feed dot stuffed line: %v", err)
	}
	if got := string(guard.Content()); got != ".leading\r\n" {
		t.Fatalf("content = %q, want one leading dot removed", got)
	}
}

func TestTerminatorRequiresCarriageReturnLineFeed(t *testing.T) {
	guard := newSmtpGuard()
	beginData(t, guard)
	if _, err := guard.FeedLine([]byte("plain\n")); !errors.Is(err, impl.ErrProtocolViolation) {
		t.Fatalf("bare newline err = %v, want ErrProtocolViolation", err)
	}
	if action, err := guard.FeedLine([]byte(".\r\n")); err != nil || action != impl.ActionTerminated {
		t.Fatalf("proper terminator = %v, %v", action, err)
	}
	result, err := guard.FinishTransaction()
	if err != nil {
		t.Fatalf("finish transaction: %v", err)
	}
	if result.Accepted {
		t.Fatal("bare newline violation must reject the transaction")
	}
	if result.Reason == "" {
		t.Fatal("rejected transaction must report a reason")
	}
}

func TestLineLengthLimitMarksReject(t *testing.T) {
	guard := impl.NewSmtpDataTerminationGuard(impl.Limits{
		MaxLineBytes:    8,
		MaxMessageBytes: 200,
		MaxRecipients:   3,
		MaxDrainBytes:   100,
	})
	beginData(t, guard)
	if _, err := guard.FeedLine([]byte("0123456789\r\n")); !errors.Is(err, impl.ErrLineLimit) {
		t.Fatalf("long line err = %v, want ErrLineLimit", err)
	}
	if action, err := guard.FeedLine([]byte(".\r\n")); err != nil || action != impl.ActionTerminated {
		t.Fatalf("terminator after overlong line = %v, %v", action, err)
	}
	result, err := guard.FinishTransaction()
	if err != nil {
		t.Fatalf("finish transaction: %v", err)
	}
	if result.Accepted {
		t.Fatal("overlong line must reject the transaction")
	}
}

func TestMessageByteLimitMarksReject(t *testing.T) {
	guard := impl.NewSmtpDataTerminationGuard(impl.Limits{
		MaxLineBytes:    80,
		MaxMessageBytes: 10,
		MaxRecipients:   3,
		MaxDrainBytes:   100,
	})
	beginData(t, guard)
	if _, err := guard.FeedLine([]byte("12345678\r\n")); err != nil {
		t.Fatalf("first line: %v", err)
	}
	if _, err := guard.FeedLine([]byte("12345678\r\n")); !errors.Is(err, impl.ErrMessageLimit) {
		t.Fatalf("second line err = %v, want ErrMessageLimit", err)
	}
	if action, err := guard.FeedLine([]byte(".\r\n")); err != nil || action != impl.ActionTerminated {
		t.Fatalf("terminator after message limit = %v, %v", action, err)
	}
	result, err := guard.FinishTransaction()
	if err != nil {
		t.Fatalf("finish transaction: %v", err)
	}
	if result.Accepted {
		t.Fatal("message over limit must reject the transaction")
	}
}

func TestFinishWithoutTerminatorRejected(t *testing.T) {
	guard := newSmtpGuard()
	beginData(t, guard)
	if _, err := guard.FeedLine([]byte("partial\r\n")); err != nil {
		t.Fatalf("feed partial line: %v", err)
	}
	_, err := guard.FinishTransaction()
	if !errors.Is(err, impl.ErrNotTerminated) {
		t.Fatalf("finish without terminator err = %v, want ErrNotTerminated", err)
	}
}

func TestChunkedSequenceAccepted(t *testing.T) {
	guard := newSmtpGuard()
	beginChunked(t, guard)
	if action, err := guard.FeedChunk(0, []byte("abc")); err != nil || action != impl.ActionContinue {
		t.Fatalf("chunk 0 = %v, %v", action, err)
	}
	if action, err := guard.FeedChunk(1, []byte("def")); err != nil || action != impl.ActionContinue {
		t.Fatalf("chunk 1 = %v, %v", action, err)
	}
	if action, err := guard.EndChunk(); err != nil || action != impl.ActionTerminated {
		t.Fatalf("end chunk = %v, %v", action, err)
	}
	if got := string(guard.Content()); got != "abcdef" {
		t.Fatalf("content = %q, want abcdef", got)
	}
	result, err := guard.FinishTransaction()
	if err != nil {
		t.Fatalf("finish transaction: %v", err)
	}
	if !result.Accepted || result.MessageBytes != 6 {
		t.Fatalf("result = %+v, want accepted with 6 bytes", result)
	}
}

func TestChunkSequenceGapRejected(t *testing.T) {
	guard := newSmtpGuard()
	beginChunked(t, guard)
	if _, err := guard.FeedChunk(0, []byte("abc")); err != nil {
		t.Fatalf("chunk 0: %v", err)
	}
	if _, err := guard.FeedChunk(2, []byte("def")); !errors.Is(err, impl.ErrChunkSequence) {
		t.Fatalf("gap err = %v, want ErrChunkSequence", err)
	}
}

func TestFinalChunkOnlyOnce(t *testing.T) {
	guard := newSmtpGuard()
	beginChunked(t, guard)
	if _, err := guard.FeedChunk(0, []byte("abc")); err != nil {
		t.Fatalf("chunk 0: %v", err)
	}
	if _, err := guard.EndChunk(); err != nil {
		t.Fatalf("end chunk: %v", err)
	}
	if _, err := guard.EndChunk(); !errors.Is(err, impl.ErrFinalChunkTwice) {
		t.Fatalf("second end chunk err = %v, want ErrFinalChunkTwice", err)
	}
}

func TestChunkModeRejectsDataLine(t *testing.T) {
	guard := newSmtpGuard()
	beginChunked(t, guard)
	if _, err := guard.FeedLine([]byte("plain\r\n")); !errors.Is(err, impl.ErrModeMix) {
		t.Fatalf("data line in chunked mode err = %v, want ErrModeMix", err)
	}
}

func TestAbortDiscardsTransaction(t *testing.T) {
	guard := newSmtpGuard()
	beginData(t, guard)
	if _, err := guard.FeedLine([]byte("secret\r\n")); err != nil {
		t.Fatalf("feed secret: %v", err)
	}
	guard.Abort()
	if got := guard.Phase(); got != impl.PhaseCommand {
		t.Fatalf("phase after abort = %v, want command", got)
	}
	if len(guard.Content()) != 0 {
		t.Fatalf("content after abort = %q, want empty", guard.Content())
	}
	if err := guard.AddRecipient(); err != nil {
		t.Fatalf("add recipient after abort: %v", err)
	}
	if err := guard.BeginData(); err != nil {
		t.Fatalf("begin data after abort: %v", err)
	}
}

func TestSnapshotRestoreKeepsBuffered(t *testing.T) {
	guard := newSmtpGuard()
	beginData(t, guard)
	if _, err := guard.FeedLine([]byte("part\r\n")); err != nil {
		t.Fatalf("feed part: %v", err)
	}
	snap := guard.Snapshot()
	guard.Abort()
	if err := guard.Restore(snap); err != nil {
		t.Fatalf("restore snapshot: %v", err)
	}
	if got := guard.Phase(); got != impl.PhaseData {
		t.Fatalf("phase after restore = %v, want data", got)
	}
	if got := string(guard.Content()); got != "part\r\n" {
		t.Fatalf("content after restore = %q", got)
	}
}

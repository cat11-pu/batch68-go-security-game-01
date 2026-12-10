package task

import (
	"errors"
	"slices"
	"sync"
	"testing"

	impl "gsb/batch68-go-security-tsa-timestamp-authority"
)

func testTSAConfig() impl.Config {
	return impl.Config{
		MaxKeys:       4,
		MaxTokens:     8,
		MaxChainCerts: 3,
		MaxScan:       32,
	}
}

func newTSA(t *testing.T) *impl.TimestampAuthority {
	t.Helper()
	return impl.NewTimestampAuthority(testTSAConfig())
}

func mustKey(t *testing.T, authority *impl.TimestampAuthority, id string) impl.KeyView {
	t.Helper()
	view, err := authority.RegisterSigningKey(id)
	if err != nil {
		t.Fatalf("RegisterSigningKey(%s): %v", id, err)
	}
	return view
}

func mustStamp(t *testing.T, authority *impl.TimestampAuthority, digest, nonce string) impl.IssueReceipt {
	t.Helper()
	receipt, err := authority.Timestamp(digest, nonce)
	if err != nil {
		t.Fatalf("Timestamp(%s, %s): %v", digest, nonce, err)
	}
	checkTSAScan(t, receipt.Scanned, authority.Config().MaxScan)
	return receipt
}

func checkTSAScan(t *testing.T, scanned, max int) {
	t.Helper()
	if scanned < 1 || scanned > max {
		t.Fatalf("operation scanned %d entries, want between 1 and %d", scanned, max)
	}
}

func TestNewAuthorityReportsEmptyShape(t *testing.T) {
	authority := impl.NewTimestampAuthority(testTSAConfig())
	if got := authority.Config(); got != testTSAConfig() {
		t.Fatalf("Config() = %+v, want %+v", got, testTSAConfig())
	}
	if got := authority.Generation(); got != 0 {
		t.Fatalf("Generation() = %d, want 0", got)
	}
	if got := authority.KeyCount(); got != 0 {
		t.Fatalf("KeyCount() = %d, want 0", got)
	}
	if got := authority.Keys(); len(got) != 0 {
		t.Fatalf("Keys() = %v, want none", got)
	}
	if view, ok := authority.Key("g1"); ok || view.ID != "" {
		t.Fatalf("Key(g1) = %+v/%v, want no key", view, ok)
	}
	if view, ok := authority.CurrentKey(); ok || view.ID != "" {
		t.Fatalf("CurrentKey() = %+v/%v, want no current key", view, ok)
	}
	if got := authority.Certificates("g1"); len(got) != 0 {
		t.Fatalf("Certificates(g1) = %v, want none", got)
	}
	if got := authority.ChainDepth("g1"); got != 0 {
		t.Fatalf("ChainDepth(g1) = %d, want 0", got)
	}
	if view, ok := authority.Token("tk-1"); ok || view.ID != "" {
		t.Fatalf("Token(tk-1) = %+v/%v, want no token", view, ok)
	}
	if view, ok := authority.TokenAt(1); ok || view.Sequence != 0 {
		t.Fatalf("TokenAt(1) = %+v/%v, want no token", view, ok)
	}
	if got := authority.TokenSequences(); len(got) != 0 {
		t.Fatalf("TokenSequences() = %v, want none", got)
	}
	if got := authority.Sequence(); got != 0 {
		t.Fatalf("Sequence() = %d, want 0", got)
	}
	if got := authority.Sealed(); got != 0 {
		t.Fatalf("Sealed() = %d, want 0", got)
	}
	if view, ok := authority.NonceOwner("n1"); ok || view.ID != "" {
		t.Fatalf("NonceOwner(n1) = %+v/%v, want no owner", view, ok)
	}
	if got := authority.Summary(); got != (impl.Summary{}) {
		t.Fatalf("Summary() = %+v, want zero shape", got)
	}
	if got := authority.Stats(); got != (impl.Stats{}) {
		t.Fatalf("Stats() = %+v, want zero counters", got)
	}
	if got := authority.LastIssue(); got != (impl.IssueReceipt{}) {
		t.Fatalf("LastIssue() = %+v, want zero", got)
	}
	if got := authority.LastVerify(); got != (impl.VerifyReport{}) {
		t.Fatalf("LastVerify() = %+v, want zero", got)
	}
	if got := authority.LastRetire(); got != (impl.RetireReport{}) {
		t.Fatalf("LastRetire() = %+v, want zero", got)
	}
	if got := authority.LastSeal(); got != (impl.SealReport{}) {
		t.Fatalf("LastSeal() = %+v, want zero", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate() on an empty authority: %v", err)
	}
}

func TestConfigureAcceptsShrinkAndRejectsBadBounds(t *testing.T) {
	authority := newTSA(t)
	mustKey(t, authority, "g1")
	mustKey(t, authority, "g2")
	shrink := testTSAConfig()
	shrink.MaxKeys = 1
	if err := authority.Configure(shrink); err != nil {
		t.Fatalf("Configure with a smaller key cap: %v", err)
	}
	if got := authority.Config(); got != shrink {
		t.Fatalf("Config() = %+v, want %+v", got, shrink)
	}
	if got := authority.KeyCount(); got != 2 {
		t.Fatalf("KeyCount() = %d, want the registered keys kept", got)
	}
	if _, err := authority.RegisterSigningKey("g3"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("RegisterSigningKey past the shrunken cap = %v, want ErrKeyLimit", err)
	}
	if err := authority.Configure(impl.Config{}); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with zero bounds = %v, want ErrConfig", err)
	}
	negative := testTSAConfig()
	negative.MaxChainCerts = -1
	if err := authority.Configure(negative); !errors.Is(err, impl.ErrConfig) {
		t.Fatalf("Configure with a negative chain cap = %v, want ErrConfig", err)
	}
	if got := authority.Config(); got != shrink {
		t.Fatalf("Config() after rejected configures = %+v, want %+v", got, shrink)
	}
	wide := testTSAConfig()
	wide.MaxKeys = 6
	if err := authority.Configure(wide); err != nil {
		t.Fatalf("Configure(%+v): %v", wide, err)
	}
	mustKey(t, authority, "g3")
	stats := authority.Stats()
	if stats.Keys != 3 || stats.Rejected != 3 || stats.KeysHeld != 3 || stats.Revision != 3 {
		t.Fatalf("Stats() = %+v, want three keys and three rejections", stats)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRegisterRotateAndRetireSigningKeys(t *testing.T) {
	authority := newTSA(t)
	first := mustKey(t, authority, "g1")
	if first != (impl.KeyView{ID: "g1", Generation: 1, Current: true}) {
		t.Fatalf("RegisterSigningKey(g1) = %+v, want the first key to be current", first)
	}
	second := mustKey(t, authority, "g2")
	if second != (impl.KeyView{ID: "g2", Generation: 1}) {
		t.Fatalf("RegisterSigningKey(g2) = %+v, want a waiting key", second)
	}
	if view, ok := authority.CurrentKey(); !ok || view.ID != "g1" {
		t.Fatalf("CurrentKey() = %+v/%v, want g1", view, ok)
	}
	rotated, err := authority.RotateSigningKey("g2")
	if err != nil {
		t.Fatalf("RotateSigningKey(g2): %v", err)
	}
	if rotated != (impl.KeyView{ID: "g2", Generation: 2, Current: true}) {
		t.Fatalf("RotateSigningKey(g2) = %+v, want the current key at generation two", rotated)
	}
	if view, ok := authority.Key("g1"); !ok || view.Current {
		t.Fatalf("Key(g1) = %+v/%v, want the previous key demoted", view, ok)
	}
	retired, err := authority.RetireSigningKey("g1")
	if err != nil {
		t.Fatalf("RetireSigningKey(g1): %v", err)
	}
	if retired != (impl.RetireReport{KeyID: "g1", Retired: 1, Current: "g2", Revision: 4}) {
		t.Fatalf("RetireSigningKey(g1) = %+v, want the retirement at revision 4", retired)
	}
	if view, ok := authority.Key("g1"); !ok || !view.Retired || view.Current {
		t.Fatalf("Key(g1) = %+v/%v, want a retired key", view, ok)
	}
	cert, err := authority.AppendCertificate("g2", "tsa-leaf", "tsa-root", 7)
	if err != nil {
		t.Fatalf("AppendCertificate: %v", err)
	}
	if cert != (impl.CertView{KeyID: "g2", Subject: "tsa-leaf", Issuer: "tsa-root", Serial: 7, Depth: 1}) {
		t.Fatalf("AppendCertificate = %+v, want the first chain entry", cert)
	}
	if _, err := authority.AppendCertificate("g2", "tsa-inter", "tsa-root", 8); err != nil {
		t.Fatalf("AppendCertificate(tsa-inter): %v", err)
	}
	if got := authority.ChainDepth("g2"); got != 2 {
		t.Fatalf("ChainDepth(g2) = %d, want 2", got)
	}
	if got := authority.Certificates("g2"); len(got) != 2 || got[1].Depth != 2 {
		t.Fatalf("Certificates(g2) = %+v, want two chained certificates", got)
	}
	if _, err := authority.AppendCertificate("g2", "tsa-leaf", "tsa-root", 9); !errors.Is(err, impl.ErrDuplicateCert) {
		t.Fatalf("repeated certificate subject = %v, want ErrDuplicateCert", err)
	}
	if _, err := authority.RetireSigningKey("g2"); !errors.Is(err, impl.ErrKeyState) {
		t.Fatalf("retiring the current key = %v, want ErrKeyState", err)
	}
	if _, err := authority.RetireSigningKey("g1"); !errors.Is(err, impl.ErrKeyState) {
		t.Fatalf("retiring a retired key = %v, want ErrKeyState", err)
	}
	if _, err := authority.RotateSigningKey("ghost"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("rotating an unknown key = %v, want ErrUnknownKey", err)
	}
	stats := authority.Stats()
	if stats.Keys != 2 || stats.Rotations != 1 || stats.Retires != 1 || stats.Certs != 2 || stats.Rejected != 4 {
		t.Fatalf("Stats() = %+v, want two keys over four rejections", stats)
	}
	if got := authority.Generation(); got != 6 {
		t.Fatalf("Generation() = %d, want 6", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestTimestampIssuesMonotonicTokens(t *testing.T) {
	authority := newTSA(t)
	mustKey(t, authority, "g1")
	first := mustStamp(t, authority, "digest-1", "nonce-1")
	first.Scanned = 0
	if first != (impl.IssueReceipt{Token: first.Token, Sequence: 1, KeyID: "g1", KeyGeneration: 1, Revision: 2}) {
		t.Fatalf("Timestamp(digest-1) = %+v, want sequence one at revision 2", first)
	}
	second := mustStamp(t, authority, "digest-2", "nonce-2")
	second.Scanned = 0
	if second != (impl.IssueReceipt{Token: second.Token, Sequence: 2, KeyID: "g1", KeyGeneration: 1, Revision: 3}) {
		t.Fatalf("Timestamp(digest-2) = %+v, want sequence two at revision 3", second)
	}
	if got := authority.Sequence(); got != 2 {
		t.Fatalf("Sequence() = %d, want 2", got)
	}
	if got := authority.TokenSequences(); !slices.Equal(got, []uint64{1, 2}) {
		t.Fatalf("TokenSequences() = %v, want [1 2]", got)
	}
	if view, ok := authority.TokenAt(2); !ok || view.Digest != "digest-2" || view.Nonce != "nonce-2" {
		t.Fatalf("TokenAt(2) = %+v/%v, want the second token", view, ok)
	}
	if view, ok := authority.NonceOwner("nonce-1"); !ok || view.Sequence != 1 {
		t.Fatalf("NonceOwner(nonce-1) = %+v/%v, want the first token", view, ok)
	}
	if got := authority.Summary(); got != (impl.Summary{
		Keys: 1, Current: 1, Tokens: 2, Sequence: 2, Revision: 3,
	}) {
		t.Fatalf("Summary() = %+v, want two tokens over one current key", got)
	}
	if got := authority.Stats(); got.Issued != 2 || got.TokensHeld != 2 || got.KeysHeld != 1 || got.Revision != 3 {
		t.Fatalf("Stats() = %+v, want two issued tokens", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRotateThenTimestampKeepsSequence(t *testing.T) {
	authority := newTSA(t)
	mustKey(t, authority, "g1")
	first := mustStamp(t, authority, "digest-1", "nonce-1")
	if _, err := authority.RotateSigningKey("g2"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("rotating an unregistered key = %v, want ErrUnknownKey", err)
	}
	mustKey(t, authority, "g2")
	if _, err := authority.RotateSigningKey("g2"); err != nil {
		t.Fatalf("RotateSigningKey(g2): %v", err)
	}
	second := mustStamp(t, authority, "digest-2", "nonce-2")
	if second.Sequence != 2 || second.Token == "" {
		t.Fatalf("Timestamp(digest-2) = %+v, want sequence two after the rotation", second)
	}
	if second.Sequence != first.Sequence+1 {
		t.Fatalf("sequence after the rotation = %d, want %d", second.Sequence, first.Sequence+1)
	}
	report, err := authority.VerifyToken(second.Token)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if !report.Valid || report.Sequence != 2 || report.Sealed {
		t.Fatalf("VerifyToken = %+v, want a valid unsealed second token", report)
	}
	if view, ok := authority.CurrentKey(); !ok || view.ID != "g2" || view.Generation != 2 {
		t.Fatalf("CurrentKey() = %+v/%v, want g2 at generation two", view, ok)
	}
	stats := authority.Stats()
	if stats.Issued != 2 || stats.Verified != 1 || stats.Rotations != 1 {
		t.Fatalf("Stats() = %+v, want two issued tokens and one verification", stats)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestPrepareAndCommitRequest(t *testing.T) {
	authority := newTSA(t)
	mustKey(t, authority, "g1")
	request, err := authority.PrepareRequest("digest-1", "nonce-1")
	if err != nil {
		t.Fatalf("PrepareRequest: %v", err)
	}
	if request.Sequence != 1 || request.KeyID != "g1" || request.KeyGeneration != 1 || request.Revision != 2 {
		t.Fatalf("PrepareRequest = %+v, want sequence one bound to g1 at revision 2", request)
	}
	if got := authority.TokenSequences(); len(got) != 0 {
		t.Fatalf("TokenSequences() after a prepared request = %v, want none", got)
	}
	if got := authority.Sequence(); got != 1 {
		t.Fatalf("Sequence() after a prepared request = %d, want 1", got)
	}
	receipt, err := authority.CommitRequest(request.ID)
	if err != nil {
		t.Fatalf("CommitRequest: %v", err)
	}
	receipt.Scanned = 0
	if receipt != (impl.IssueReceipt{Token: receipt.Token, Sequence: 1, KeyID: "g1", KeyGeneration: 1, Revision: 3}) {
		t.Fatalf("CommitRequest = %+v, want the committed token at revision 3", receipt)
	}
	if got := authority.TokenSequences(); !slices.Equal(got, []uint64{1}) {
		t.Fatalf("TokenSequences() = %v, want one committed token", got)
	}
	if _, err := authority.CommitRequest(request.ID); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("repeated CommitRequest = %v, want ErrUnknownRequest", err)
	}
	report, err := authority.VerifyToken(receipt.Token)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if !report.Valid || report.Sequence != 1 || report.Revision != 4 {
		t.Fatalf("VerifyToken = %+v, want the committed token verified at revision 4", report)
	}
	stats := authority.Stats()
	if stats.Issued != 1 || stats.Verified != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want one issued token and one rejection", stats)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSealMarksTokenWindow(t *testing.T) {
	authority := newTSA(t)
	mustKey(t, authority, "g1")
	first := mustStamp(t, authority, "digest-1", "nonce-1")
	second := mustStamp(t, authority, "digest-2", "nonce-2")
	third := mustStamp(t, authority, "digest-3", "nonce-3")
	if first.Sequence != 1 || second.Sequence != 2 || third.Sequence != 3 {
		t.Fatalf("sequences = %d/%d/%d, want 1/2/3", first.Sequence, second.Sequence, third.Sequence)
	}
	report, err := authority.Seal(2)
	if err != nil {
		t.Fatalf("Seal(2): %v", err)
	}
	checkTSAScan(t, report.Scanned, testTSAConfig().MaxScan)
	report.Scanned = 0
	if report != (impl.SealReport{UpTo: 2, Sealed: 2, Tokens: 2, Revision: 5}) {
		t.Fatalf("Seal(2) = %+v, want the first two tokens sealed at revision 5", report)
	}
	if got := authority.Sealed(); got != 2 {
		t.Fatalf("Sealed() = %d, want 2", got)
	}
	if view, ok := authority.TokenAt(1); !ok || !view.Sealed {
		t.Fatalf("TokenAt(1) = %+v/%v, want the sealed first token", view, ok)
	}
	if view, ok := authority.TokenAt(3); !ok || view.Sealed {
		t.Fatalf("TokenAt(3) = %+v/%v, want the unsealed third token", view, ok)
	}
	verified, err := authority.VerifyToken(second.Token)
	if err != nil {
		t.Fatalf("VerifyToken: %v", err)
	}
	if !verified.Valid || !verified.Sealed || verified.Sequence != 2 || verified.Revision != 6 {
		t.Fatalf("VerifyToken = %+v, want the sealed window reported at revision 6", verified)
	}
	again, err := authority.Seal(1)
	if err != nil {
		t.Fatalf("repeated Seal(1): %v", err)
	}
	again.Scanned = 0
	if again != (impl.SealReport{UpTo: 1, Sealed: 2, Tokens: 0, Revision: 6}) {
		t.Fatalf("repeated Seal(1) = %+v, want no change at revision 6", again)
	}
	if _, err := authority.Seal(9); !errors.Is(err, impl.ErrSealOrder) {
		t.Fatalf("Seal past the issued range = %v, want ErrSealOrder", err)
	}
	if got := authority.LastSeal(); got != again {
		t.Fatalf("LastSeal() = %+v, want %+v", got, again)
	}
	stats := authority.Stats()
	if stats.Seals != 1 || stats.Issued != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats() = %+v, want three tokens and one seal", stats)
	}
	if view, ok := authority.Token(third.Token); !ok || view.Sequence != 3 {
		t.Fatalf("Token(third) = %+v/%v, want the third token intact", view, ok)
	}
}

func TestRejectMalformedTimestampArguments(t *testing.T) {
	authority := newTSA(t)
	mustKey(t, authority, "g1")
	if _, err := authority.Timestamp("", "nonce-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Timestamp with an empty digest = %v, want ErrArgument", err)
	}
	if _, err := authority.Timestamp("digest-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Timestamp with an empty nonce = %v, want ErrArgument", err)
	}
	receipt := mustStamp(t, authority, "digest-1", "nonce-1")
	if _, err := authority.Timestamp("digest-2", "nonce-1"); !errors.Is(err, impl.ErrDuplicateNonce) {
		t.Fatalf("Timestamp with a used nonce = %v, want ErrDuplicateNonce", err)
	}
	if _, err := authority.VerifyToken("ghost"); !errors.Is(err, impl.ErrUnknownToken) {
		t.Fatalf("VerifyToken on an unknown token = %v, want ErrUnknownToken", err)
	}
	if _, err := authority.Seal(0); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("Seal(0) = %v, want ErrArgument", err)
	}
	if view, ok := authority.Token(receipt.Token); !ok || view.Nonce != "nonce-1" {
		t.Fatalf("Token() = %+v/%v, want the accepted token unchanged", view, ok)
	}
	if got := authority.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want rejected calls to leave it at 2", got)
	}
	stats := authority.Stats()
	if stats.Issued != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one issue and five rejections", stats)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectRetiredAndUnknownSigningKeys(t *testing.T) {
	authority := newTSA(t)
	if _, err := authority.RotateSigningKey("ghost"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("rotating an unknown key = %v, want ErrUnknownKey", err)
	}
	if _, err := authority.RetireSigningKey("ghost"); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("retiring an unknown key = %v, want ErrUnknownKey", err)
	}
	if _, err := authority.AppendCertificate("ghost", "leaf", "root", 1); !errors.Is(err, impl.ErrUnknownKey) {
		t.Fatalf("appending to an unknown key = %v, want ErrUnknownKey", err)
	}
	mustKey(t, authority, "g1")
	if _, err := authority.RetireSigningKey("g1"); !errors.Is(err, impl.ErrKeyState) {
		t.Fatalf("retiring the current key = %v, want ErrKeyState", err)
	}
	mustKey(t, authority, "g2")
	if _, err := authority.RotateSigningKey("g2"); err != nil {
		t.Fatalf("RotateSigningKey(g2): %v", err)
	}
	if _, err := authority.RetireSigningKey("g2"); !errors.Is(err, impl.ErrKeyState) {
		t.Fatalf("retiring the current key = %v, want ErrKeyState", err)
	}
	report, err := authority.RetireSigningKey("g1")
	if err != nil {
		t.Fatalf("RetireSigningKey(g1): %v", err)
	}
	if report != (impl.RetireReport{KeyID: "g1", Retired: 1, Current: "g2", Revision: 4}) {
		t.Fatalf("RetireSigningKey(g1) = %+v, want the retirement at revision 4", report)
	}
	if _, err := authority.RetireSigningKey("g1"); !errors.Is(err, impl.ErrKeyState) {
		t.Fatalf("retiring a retired key = %v, want ErrKeyState", err)
	}
	if _, err := authority.AppendCertificate("g1", "leaf", "root", 1); !errors.Is(err, impl.ErrKeyRetired) {
		t.Fatalf("appending to a retired key = %v, want ErrKeyRetired", err)
	}
	stats := authority.Stats()
	if stats.Keys != 2 || stats.Retires != 1 || stats.Rejected != 6 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want one retirement over six rejections", stats)
	}
	if view, ok := authority.Key("g1"); !ok || !view.Retired || view.Tokens != 0 {
		t.Fatalf("Key(g1) = %+v/%v, want the retirement tombstone", view, ok)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectMalformedRequests(t *testing.T) {
	authority := newTSA(t)
	if _, err := authority.PrepareRequest("digest-1", "nonce-1"); !errors.Is(err, impl.ErrNoSigningKey) {
		t.Fatalf("PrepareRequest without a signing key = %v, want ErrNoSigningKey", err)
	}
	mustKey(t, authority, "g1")
	if _, err := authority.PrepareRequest("", "nonce-1"); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PrepareRequest with an empty digest = %v, want ErrArgument", err)
	}
	if _, err := authority.PrepareRequest("digest-1", ""); !errors.Is(err, impl.ErrArgument) {
		t.Fatalf("PrepareRequest with an empty nonce = %v, want ErrArgument", err)
	}
	request, err := authority.PrepareRequest("digest-1", "nonce-1")
	if err != nil {
		t.Fatalf("PrepareRequest: %v", err)
	}
	if _, err := authority.PrepareRequest("digest-2", "nonce-1"); !errors.Is(err, impl.ErrDuplicateNonce) {
		t.Fatalf("PrepareRequest with a pending nonce = %v, want ErrDuplicateNonce", err)
	}
	if _, err := authority.CommitRequest("ghost"); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("CommitRequest on an unknown request = %v, want ErrUnknownRequest", err)
	}
	mustKey(t, authority, "g2")
	if _, err := authority.RotateSigningKey("g2"); err != nil {
		t.Fatalf("RotateSigningKey(g2): %v", err)
	}
	if _, err := authority.CommitRequest(request.ID); !errors.Is(err, impl.ErrStaleRequest) {
		t.Fatalf("CommitRequest after a rotation = %v, want ErrStaleRequest", err)
	}
	stats := authority.Stats()
	if stats.Issued != 0 || stats.Rejected != 6 || stats.Revision != 4 {
		t.Fatalf("Stats() = %+v, want six rejections and no issued token", stats)
	}
	if got := authority.TokenSequences(); len(got) != 0 {
		t.Fatalf("TokenSequences() = %v, want none", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestKeyTokenAndChainQuotas(t *testing.T) {
	cfg := impl.Config{
		MaxKeys:       2,
		MaxTokens:     2,
		MaxChainCerts: 2,
		MaxScan:       32,
	}
	authority := impl.NewTimestampAuthority(cfg)
	mustKey(t, authority, "g1")
	mustKey(t, authority, "g2")
	if _, err := authority.RegisterSigningKey("g3"); !errors.Is(err, impl.ErrKeyLimit) {
		t.Fatalf("RegisterSigningKey past the key capacity = %v, want ErrKeyLimit", err)
	}
	mustStamp(t, authority, "digest-1", "nonce-1")
	mustStamp(t, authority, "digest-2", "nonce-2")
	if _, err := authority.Timestamp("digest-3", "nonce-3"); !errors.Is(err, impl.ErrTokenLimit) {
		t.Fatalf("Timestamp past the token capacity = %v, want ErrTokenLimit", err)
	}
	if _, err := authority.AppendCertificate("g1", "leaf", "root", 1); err != nil {
		t.Fatalf("AppendCertificate(leaf): %v", err)
	}
	if _, err := authority.AppendCertificate("g1", "inter", "root", 2); err != nil {
		t.Fatalf("AppendCertificate(inter): %v", err)
	}
	if _, err := authority.AppendCertificate("g1", "anchor", "root", 3); !errors.Is(err, impl.ErrCertLimit) {
		t.Fatalf("AppendCertificate past the chain capacity = %v, want ErrCertLimit", err)
	}
	stats := authority.Stats()
	if stats.Keys != 2 || stats.Issued != 2 || stats.Certs != 2 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want two keys, two tokens and three rejections", stats)
	}
	if got := authority.Summary(); got != (impl.Summary{
		Keys: 2, Current: 1, Tokens: 2, Certificates: 2, Sequence: 2, Revision: 6,
	}) {
		t.Fatalf("Summary() = %+v, want two keys over two tokens", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestScanBudgetOnIssueAndSeal(t *testing.T) {
	authority := newTSA(t)
	max := authority.Config().MaxScan
	mustKey(t, authority, "g1")
	receipt := mustStamp(t, authority, "digest-1", "nonce-1")
	checkTSAScan(t, receipt.Scanned, max)
	mustStamp(t, authority, "digest-2", "nonce-2")
	report, err := authority.Seal(1)
	if err != nil {
		t.Fatalf("Seal(1): %v", err)
	}
	checkTSAScan(t, report.Scanned, max)
	if got := authority.Stats().Scanned; got < 1 || got > max {
		t.Fatalf("Stats().Scanned = %d, want between 1 and %d", got, max)
	}
	if got := authority.Sealed(); got != 1 {
		t.Fatalf("Sealed() = %d, want 1", got)
	}
	if got := authority.Generation(); got != 4 {
		t.Fatalf("Generation() = %d, want 4", got)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestSnapshotRoundTripKeepsLedger(t *testing.T) {
	source := newTSA(t)
	mustKey(t, source, "g1")
	mustKey(t, source, "g2")
	if _, err := source.RotateSigningKey("g2"); err != nil {
		t.Fatalf("RotateSigningKey(g2): %v", err)
	}
	first := mustStamp(t, source, "digest-1", "nonce-1")
	second := mustStamp(t, source, "digest-2", "nonce-2")
	if first.Sequence != 1 || second.Sequence != 2 {
		t.Fatalf("snapshot sequences = %d/%d, want 1/2", first.Sequence, second.Sequence)
	}
	if _, err := source.AppendCertificate("g2", "tsa-leaf", "tsa-root", 7); err != nil {
		t.Fatalf("AppendCertificate: %v", err)
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) < 2 {
		t.Fatalf("Snapshot returned %d bytes, want a complete payload", len(data))
	}
	fresh := impl.NewTimestampAuthority(impl.Config{
		MaxKeys:       8,
		MaxTokens:     16,
		MaxChainCerts: 6,
		MaxScan:       48,
	})
	if err := fresh.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := fresh.Config(); got != testTSAConfig() {
		t.Fatalf("Config() after restore = %+v, want the snapshot bounds", got)
	}
	if got := fresh.Generation(); got != 6 {
		t.Fatalf("Generation() after restore = %d, want 6", got)
	}
	if got := fresh.Sequence(); got != 2 {
		t.Fatalf("Sequence() after restore = %d, want 2", got)
	}
	if got := fresh.KeyCount(); got != 2 {
		t.Fatalf("KeyCount() after restore = %d, want 2", got)
	}
	if view, ok := fresh.CurrentKey(); !ok || view.ID != "g2" || view.Generation != 2 {
		t.Fatalf("CurrentKey() after restore = %+v/%v, want g2 at generation two", view, ok)
	}
	if view, ok := fresh.TokenAt(1); !ok || view.Digest != "digest-1" || view.Nonce != "nonce-1" {
		t.Fatalf("TokenAt(1) after restore = %+v/%v, want the first token", view, ok)
	}
	if view, ok := fresh.NonceOwner("nonce-2"); !ok || view.Sequence != 2 {
		t.Fatalf("NonceOwner(nonce-2) after restore = %+v/%v, want the second token", view, ok)
	}
	if got := fresh.ChainDepth("g2"); got != 1 {
		t.Fatalf("ChainDepth(g2) after restore = %d, want 1", got)
	}
	third := mustStamp(t, fresh, "digest-3", "nonce-3")
	if third.Sequence != 3 || third.Revision != 7 {
		t.Fatalf("Timestamp after restore = %+v, want sequence three at revision 7", third)
	}
	if _, err := fresh.VerifyToken(second.Token); err != nil {
		t.Fatalf("VerifyToken after restore: %v", err)
	}
	if got := fresh.Stats().Restores; got != 1 {
		t.Fatalf("Stats().Restores = %d, want 1", got)
	}
	if err := fresh.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestRejectedRestoreLeavesLedgerIntact(t *testing.T) {
	authority := newTSA(t)
	mustKey(t, authority, "g1")
	receipt := mustStamp(t, authority, "digest-1", "nonce-1")
	if _, err := authority.AppendCertificate("g1", "tsa-leaf", "tsa-root", 7); err != nil {
		t.Fatalf("AppendCertificate: %v", err)
	}
	data, err := authority.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	for i, payload := range [][]byte{nil, []byte("not-a-timestamp-snapshot"), data[:len(data)/2]} {
		if err := authority.Restore(payload); !errors.Is(err, impl.ErrSnapshot) {
			t.Fatalf("Restore(payload %d, %d bytes) = %v, want ErrSnapshot", i, len(payload), err)
		}
		if view, ok := authority.TokenAt(1); !ok || view.Nonce != "nonce-1" || view.Sealed {
			t.Fatalf("TokenAt(1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
		if view, ok := authority.Key("g1"); !ok || view.Generation != 1 || view.Retired {
			t.Fatalf("Key(g1) after rejected payload %d = %+v/%v, want it unchanged", i, view, ok)
		}
	}
	if got := authority.Stats().Restores; got != 0 {
		t.Fatalf("Stats().Restores = %d, want rejected payloads to leave it at 0", got)
	}
	if got := authority.Generation(); got != 3 {
		t.Fatalf("Generation() = %d, want rejected payloads to leave it at 3", got)
	}
	if got := authority.Sequence(); got != 1 {
		t.Fatalf("Sequence() = %d, want 1", got)
	}
	if view, ok := authority.Token(receipt.Token); !ok || view.Sequence != 1 {
		t.Fatalf("Token() = %+v/%v, want the accepted token", view, ok)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

func TestParallelTimestampsOnDistinctNonces(t *testing.T) {
	authority := newTSA(t)
	mustKey(t, authority, "g1")
	nonces := []string{"nonce-1", "nonce-2", "nonce-3", "nonce-4", "nonce-5", "nonce-6"}
	var wg sync.WaitGroup
	failures := make(chan error, len(nonces))
	for _, nonce := range nonces {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if _, err := authority.Timestamp("digest-"+id, id); err != nil {
				failures <- err
			}
		}(nonce)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("Timestamp: %v", err)
	}
	if got := authority.TokenSequences(); !slices.Equal(got, []uint64{1, 2, 3, 4, 5, 6}) {
		t.Fatalf("TokenSequences() = %v, want one token per sequence", got)
	}
	if got := authority.Sequence(); got != 6 {
		t.Fatalf("Sequence() = %d, want 6", got)
	}
	stats := authority.Stats()
	if stats.Issued != 6 || stats.Rejected != 0 || stats.TokensHeld != 6 || stats.Revision != 7 {
		t.Fatalf("Stats() = %+v, want six parallel timestamps", stats)
	}
	if err := authority.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
}

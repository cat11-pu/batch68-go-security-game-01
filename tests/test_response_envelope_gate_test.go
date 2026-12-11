package task

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch69-go-infra-response-buffer-commit"
)

func testBufferLimits() impl.BufferLimits {
	return impl.BufferLimits{
		MaxEnvelopes:           8,
		MaxBufferedBytes:       4096,
		MaxEnvelopeBytes:       2048,
		MaxSegmentsPerEnvelope: 8,
		MaxSegmentBytes:        512,
	}
}

func reserveTestEnvelope(t *testing.T, g *impl.ResponseEnvelopeGate, id string, segments int, bytesTotal int64) impl.EnvelopeView {
	t.Helper()
	envelope, err := g.ReserveEnvelope(id, segments, bytesTotal)
	if err != nil {
		t.Fatalf("ReserveEnvelope(%q, %d, %d) failed: %v", id, segments, bytesTotal, err)
	}
	return envelope
}

func appendTestSegment(t *testing.T, g *impl.ResponseEnvelopeGate, id string, seq, size int) impl.SegmentView {
	t.Helper()
	segment, err := g.AppendSegment(id, seq, bytes.Repeat([]byte("x"), size))
	if err != nil {
		t.Fatalf("AppendSegment(%q, %d, %d) failed: %v", id, seq, size, err)
	}
	return segment
}

func sealTestEnvelope(t *testing.T, g *impl.ResponseEnvelopeGate, id string) impl.ManifestView {
	t.Helper()
	manifest, err := g.SealManifest(id)
	if err != nil {
		t.Fatalf("SealManifest(%q) failed: %v", id, err)
	}
	return manifest
}

func publishTestEnvelope(t *testing.T, g *impl.ResponseEnvelopeGate, id string) impl.PublishView {
	t.Helper()
	published, err := g.PublishEnvelope(id)
	if err != nil {
		t.Fatalf("PublishEnvelope(%q) failed: %v", id, err)
	}
	return published
}

func TestApplyBoundsReplacesBufferLimits(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	next := impl.BufferLimits{
		MaxEnvelopes:           12,
		MaxBufferedBytes:       8192,
		MaxEnvelopeBytes:       4096,
		MaxSegmentsPerEnvelope: 10,
		MaxSegmentBytes:        1024,
	}
	if err := g.ApplyBounds(next); err != nil {
		t.Fatalf("ApplyBounds failed: %v", err)
	}
	if got := g.Bounds(); got != next {
		t.Fatalf("Bounds() = %+v, want %+v", got, next)
	}
}

func TestApplyBoundsRejectsInvalidLimits(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	cases := []impl.BufferLimits{
		{MaxEnvelopes: 0, MaxBufferedBytes: 10, MaxEnvelopeBytes: 10, MaxSegmentsPerEnvelope: 2, MaxSegmentBytes: 4},
		{MaxEnvelopes: 2, MaxBufferedBytes: 0, MaxEnvelopeBytes: 10, MaxSegmentsPerEnvelope: 2, MaxSegmentBytes: 4},
		{MaxEnvelopes: 2, MaxBufferedBytes: 10, MaxEnvelopeBytes: 0, MaxSegmentsPerEnvelope: 2, MaxSegmentBytes: 4},
		{MaxEnvelopes: 2, MaxBufferedBytes: 10, MaxEnvelopeBytes: 10, MaxSegmentsPerEnvelope: 0, MaxSegmentBytes: 4},
		{MaxEnvelopes: 2, MaxBufferedBytes: 10, MaxEnvelopeBytes: 10, MaxSegmentsPerEnvelope: 2, MaxSegmentBytes: 0},
	}
	for i, limits := range cases {
		if err := g.ApplyBounds(limits); !errors.Is(err, impl.ErrInvalidArgument) {
			t.Fatalf("case %d: ApplyBounds(%+v) error = %v, want ErrInvalidArgument", i, limits, err)
		}
	}
	if got := g.Bounds(); got != testBufferLimits() {
		t.Fatalf("Bounds() = %+v after rejected limits, want the original %+v", got, testBufferLimits())
	}
}

func TestFreshGateStartsEmpty(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	if seq := g.Sequence(); seq != 1 {
		t.Fatalf("Sequence() = %d, want 1 for a fresh gate", seq)
	}
	if active := g.ActiveEnvelopes(); active != 0 {
		t.Fatalf("ActiveEnvelopes() = %d, want 0", active)
	}
	if buffered := g.BufferedBytes(); buffered != 0 {
		t.Fatalf("BufferedBytes() = %d, want 0", buffered)
	}
	if ids := g.EnvelopeIDs(); len(ids) != 0 {
		t.Fatalf("EnvelopeIDs() = %+v, want none", ids)
	}
	if stats := g.Stats(); stats.Envelopes != 0 || stats.Segments != 0 || stats.Published != 0 {
		t.Fatalf("Stats() = %+v, want empty counters", stats)
	}
}

func TestReserveEnvelopeRecordsDeclaredShape(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	envelope := reserveTestEnvelope(t, g, "env-1", 2, 300)
	if envelope.ID != "env-1" || envelope.State != impl.EnvelopeAssembling ||
		envelope.DeclaredSegments != 2 || envelope.DeclaredBytes != 300 ||
		envelope.Segments != 0 || envelope.BodyBytes != 0 {
		t.Fatalf("envelope = %+v, want an empty assembling envelope declaring two segments and 300 bytes", envelope)
	}
	if envelope.Sequence != 1 {
		t.Fatalf("envelope sequence = %d, want 1", envelope.Sequence)
	}
	if got := g.DeclaredSegments("env-1"); got != 2 {
		t.Fatalf("DeclaredSegments = %d, want 2", got)
	}
	if got := g.DeclaredBytes("env-1"); got != 300 {
		t.Fatalf("DeclaredBytes = %d, want 300", got)
	}
	if stored, ok := g.EnvelopeOf("env-1"); !ok || stored.DeclaredSegments != 2 {
		t.Fatalf("EnvelopeOf = %+v/%v, want the reserved envelope", stored, ok)
	}
	if stats := g.Stats(); stats.Envelopes != 1 || stats.Assembling != 1 {
		t.Fatalf("stats = %+v, want one assembling envelope", stats)
	}
}

func TestAppendAndSealVerifyDeclaredShape(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	reserveTestEnvelope(t, g, "env-2", 3, 300)
	first := appendTestSegment(t, g, "env-2", 1, 100)
	if first.EnvelopeID != "env-2" || first.Seq != 1 || first.Bytes != 100 || first.Acked {
		t.Fatalf("first segment = %+v, want 100 unacknowledged bytes at sequence 1", first)
	}
	appendTestSegment(t, g, "env-2", 2, 100)
	if _, err := g.SealManifest("env-2"); !errors.Is(err, impl.ErrManifestMismatch) {
		t.Fatalf("seal with two of three segments error = %v, want ErrManifestMismatch", err)
	}
	envelope, ok := g.EnvelopeOf("env-2")
	if !ok || envelope.State != impl.EnvelopeAssembling || envelope.BodyBytes != 200 {
		t.Fatalf("envelope = %+v/%v, want the still-assembling 200-byte envelope", envelope, ok)
	}
	if _, ok := g.ManifestOf("env-2"); ok {
		t.Fatal("ManifestOf reports a manifest after the rejected seal")
	}
	appendTestSegment(t, g, "env-2", 3, 100)
	manifest := sealTestEnvelope(t, g, "env-2")
	if manifest.EnvelopeID != "env-2" || manifest.Segments != 3 || manifest.Bytes != 300 {
		t.Fatalf("manifest = %+v, want three segments and 300 bytes", manifest)
	}
	if manifest.Checksum == 0 {
		t.Fatal("manifest checksum is zero, want a checksum over the assembled segments")
	}
	sealed, ok := g.EnvelopeOf("env-2")
	if !ok || sealed.State != impl.EnvelopeSealed || sealed.BodyBytes != 300 {
		t.Fatalf("envelope = %+v/%v, want the sealed envelope", sealed, ok)
	}
	if stored, ok := g.ManifestOf("env-2"); !ok || stored.Checksum != manifest.Checksum {
		t.Fatalf("ManifestOf = %+v/%v, want the sealed manifest", stored, ok)
	}
	if stats := g.Stats(); stats.Sealed != 1 || stats.BodyBytes != 300 || stats.BufferedBytes != 300 {
		t.Fatalf("stats = %+v, want one sealed envelope holding 300 bytes", stats)
	}
}

func TestPublishAndDrainSegments(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	reserveTestEnvelope(t, g, "env-3", 2, 120)
	appendTestSegment(t, g, "env-3", 1, 80)
	appendTestSegment(t, g, "env-3", 2, 40)
	sealTestEnvelope(t, g, "env-3")
	published := publishTestEnvelope(t, g, "env-3")
	if published.EnvelopeID != "env-3" || published.Segments != 2 || published.Bytes != 120 || published.Cursor != 0 {
		t.Fatalf("publish = %+v, want two segments and 120 bytes with an empty cursor", published)
	}
	if envelope, ok := g.EnvelopeOf("env-3"); !ok || envelope.State != impl.EnvelopePublished {
		t.Fatalf("envelope = %+v/%v, want the published state", envelope, ok)
	}
	if buffered := g.BufferedBytes(); buffered != 120 {
		t.Fatalf("BufferedBytes = %d, want 120 before delivery", buffered)
	}
	first, err := g.PullSegment("env-3")
	if err != nil {
		t.Fatalf("PullSegment failed: %v", err)
	}
	if first.Seq != 1 || first.Bytes != 80 || first.Acked {
		t.Fatalf("first segment = %+v, want 80 unacknowledged bytes at sequence 1", first)
	}
	cursor, err := g.AckSegment("env-3", 1)
	if err != nil {
		t.Fatalf("AckSegment failed: %v", err)
	}
	if cursor.Acked != 1 || cursor.Next != 2 || cursor.RemainingBytes != 40 {
		t.Fatalf("cursor = %+v, want one acknowledged segment and 40 bytes left", cursor)
	}
	if buffered := g.BufferedBytes(); buffered != 40 {
		t.Fatalf("BufferedBytes = %d, want the remaining 40 bytes", buffered)
	}
	if stored, ok := g.SegmentOf("env-3", 1); !ok || !stored.Acked {
		t.Fatalf("SegmentOf(1) = %+v/%v, want it acknowledged", stored, ok)
	}
	second, err := g.PullSegment("env-3")
	if err != nil {
		t.Fatalf("PullSegment of the second segment failed: %v", err)
	}
	if second.Seq != 2 || second.Bytes != 40 {
		t.Fatalf("second segment = %+v, want 40 bytes at sequence 2", second)
	}
	if _, err := g.AckSegment("env-3", 2); err != nil {
		t.Fatalf("AckSegment of the second segment failed: %v", err)
	}
	if envelope, ok := g.EnvelopeOf("env-3"); !ok || envelope.State != impl.EnvelopeDrained {
		t.Fatalf("envelope = %+v/%v, want the drained state", envelope, ok)
	}
	if buffered := g.BufferedBytes(); buffered != 0 {
		t.Fatalf("BufferedBytes = %d, want 0 after the drain", buffered)
	}
	if _, err := g.PullSegment("env-3"); !errors.Is(err, impl.ErrDrainComplete) {
		t.Fatalf("pull after the drain error = %v, want ErrDrainComplete", err)
	}
	released, err := g.ReleaseEnvelope("env-3")
	if err != nil {
		t.Fatalf("ReleaseEnvelope failed: %v", err)
	}
	if released.State != impl.EnvelopeReleased {
		t.Fatalf("released envelope = %+v, want the released state", released)
	}
	if _, ok := g.EnvelopeOf("env-3"); ok {
		t.Fatal("EnvelopeOf reports the released envelope")
	}
	if ids := g.EnvelopeIDs(); len(ids) != 0 {
		t.Fatalf("EnvelopeIDs = %+v, want none after the release", ids)
	}
	if stats := g.Stats(); stats.Drained != 1 || stats.Released != 1 || stats.ForwardedBytes != 120 {
		t.Fatalf("stats = %+v, want one drained envelope with 120 forwarded bytes", stats)
	}
}

func TestAppendRejectsOutOfOrderSegments(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	reserveTestEnvelope(t, g, "env-4", 3, 300)
	appendTestSegment(t, g, "env-4", 1, 100)
	if _, err := g.AppendSegment("env-4", 3, bytes.Repeat([]byte("x"), 100)); !errors.Is(err, impl.ErrSegmentOrder) {
		t.Fatalf("gap in segment sequence error = %v, want ErrSegmentOrder", err)
	}
	if _, err := g.AppendSegment("env-4", 1, bytes.Repeat([]byte("x"), 100)); !errors.Is(err, impl.ErrSegmentDuplicate) {
		t.Fatalf("duplicate segment sequence error = %v, want ErrSegmentDuplicate", err)
	}
	envelope, ok := g.EnvelopeOf("env-4")
	if !ok || envelope.Segments != 1 || envelope.BodyBytes != 100 {
		t.Fatalf("envelope = %+v/%v, want the single accepted segment", envelope, ok)
	}
	if stats := g.Stats(); stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two rejected appends", stats)
	}
	appendTestSegment(t, g, "env-4", 2, 100)
	appendTestSegment(t, g, "env-4", 3, 100)
	sealTestEnvelope(t, g, "env-4")
}

func TestAppendRejectsTerminalEnvelopes(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	if _, err := g.AppendSegment("env-missing", 1, []byte("x")); !errors.Is(err, impl.ErrEnvelopeMissing) {
		t.Fatalf("append to an unknown envelope error = %v, want ErrEnvelopeMissing", err)
	}
	reserveTestEnvelope(t, g, "env-s", 1, 50)
	appendTestSegment(t, g, "env-s", 1, 50)
	sealTestEnvelope(t, g, "env-s")
	if _, err := g.AppendSegment("env-s", 2, []byte("x")); !errors.Is(err, impl.ErrEnvelopeSealed) {
		t.Fatalf("append after seal error = %v, want ErrEnvelopeSealed", err)
	}
	publishTestEnvelope(t, g, "env-s")
	if _, err := g.AppendSegment("env-s", 2, []byte("x")); !errors.Is(err, impl.ErrEnvelopePublished) {
		t.Fatalf("append after publish error = %v, want ErrEnvelopePublished", err)
	}
	reserveTestEnvelope(t, g, "env-q", 1, 50)
	appendTestSegment(t, g, "env-q", 1, 50)
	if _, err := g.DetachPeer("env-q"); err != nil {
		t.Fatalf("DetachPeer failed: %v", err)
	}
	if _, err := g.AppendSegment("env-q", 2, []byte("x")); !errors.Is(err, impl.ErrEnvelopeQuarantined) {
		t.Fatalf("append to a quarantined envelope error = %v, want ErrEnvelopeQuarantined", err)
	}
	reserveTestEnvelope(t, g, "env-d", 1, 50)
	appendTestSegment(t, g, "env-d", 1, 50)
	sealTestEnvelope(t, g, "env-d")
	publishTestEnvelope(t, g, "env-d")
	if _, err := g.AckSegment("env-d", 1); err != nil {
		t.Fatalf("AckSegment failed: %v", err)
	}
	if _, err := g.AppendSegment("env-d", 2, []byte("x")); !errors.Is(err, impl.ErrEnvelopeDrained) {
		t.Fatalf("append to a drained envelope error = %v, want ErrEnvelopeDrained", err)
	}
}

func TestPullAndAckOrderEnforced(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	reserveTestEnvelope(t, g, "env-5", 2, 100)
	appendTestSegment(t, g, "env-5", 1, 50)
	appendTestSegment(t, g, "env-5", 2, 50)
	if _, err := g.PullSegment("env-5"); !errors.Is(err, impl.ErrNotPublished) {
		t.Fatalf("pull before publish error = %v, want ErrNotPublished", err)
	}
	sealTestEnvelope(t, g, "env-5")
	publishTestEnvelope(t, g, "env-5")
	if _, err := g.AckSegment("env-5", 2); !errors.Is(err, impl.ErrAckOrder) {
		t.Fatalf("ack of the second segment first error = %v, want ErrAckOrder", err)
	}
	if _, err := g.AckSegment("env-5", 1); err != nil {
		t.Fatalf("AckSegment of the first segment failed: %v", err)
	}
	if _, err := g.AckSegment("env-5", 1); !errors.Is(err, impl.ErrAckOrder) {
		t.Fatalf("repeated ack error = %v, want ErrAckOrder", err)
	}
	if _, err := g.PullSegment("env-5"); err != nil {
		t.Fatalf("PullSegment of the second segment failed: %v", err)
	}
	if _, err := g.AckSegment("env-5", 2); err != nil {
		t.Fatalf("AckSegment of the second segment failed: %v", err)
	}
	if _, err := g.AckSegment("env-5", 1); !errors.Is(err, impl.ErrEnvelopeDrained) {
		t.Fatalf("ack after the drain error = %v, want ErrEnvelopeDrained", err)
	}
}

func TestDetachPeerQuarantinesOrStopsDelivery(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	reserveTestEnvelope(t, g, "env-6a", 1, 50)
	appendTestSegment(t, g, "env-6a", 1, 50)
	quarantined, err := g.DetachPeer("env-6a")
	if err != nil {
		t.Fatalf("DetachPeer failed: %v", err)
	}
	if quarantined.State != impl.EnvelopeQuarantined || !quarantined.PeerGone {
		t.Fatalf("envelope = %+v, want a quarantined envelope with a gone peer", quarantined)
	}
	if buffered := g.BufferedBytes(); buffered != 0 {
		t.Fatalf("BufferedBytes = %d, want 0 after the quarantine", buffered)
	}
	if _, err := g.PublishEnvelope("env-6a"); !errors.Is(err, impl.ErrEnvelopeQuarantined) {
		t.Fatalf("publish of a quarantined envelope error = %v, want ErrEnvelopeQuarantined", err)
	}
	if _, err := g.ReleaseEnvelope("env-6a"); err != nil {
		t.Fatalf("ReleaseEnvelope failed: %v", err)
	}
	reserveTestEnvelope(t, g, "env-6b", 1, 50)
	appendTestSegment(t, g, "env-6b", 1, 50)
	sealTestEnvelope(t, g, "env-6b")
	publishTestEnvelope(t, g, "env-6b")
	detached, err := g.DetachPeer("env-6b")
	if err != nil {
		t.Fatalf("DetachPeer on a published envelope failed: %v", err)
	}
	if detached.State != impl.EnvelopePublished || !detached.PeerGone {
		t.Fatalf("envelope = %+v, want the published envelope marked peer gone", detached)
	}
	if _, err := g.PullSegment("env-6b"); !errors.Is(err, impl.ErrPeerGone) {
		t.Fatalf("pull after peer detach error = %v, want ErrPeerGone", err)
	}
	if _, err := g.AckSegment("env-6b", 1); !errors.Is(err, impl.ErrPeerGone) {
		t.Fatalf("ack after peer detach error = %v, want ErrPeerGone", err)
	}
	released, err := g.ReleaseEnvelope("env-6b")
	if err != nil {
		t.Fatalf("ReleaseEnvelope of the detached envelope failed: %v", err)
	}
	if released.State != impl.EnvelopeReleased {
		t.Fatalf("envelope = %+v, want the released state", released)
	}
	if buffered := g.BufferedBytes(); buffered != 0 {
		t.Fatalf("BufferedBytes = %d, want 0 after releasing the detached envelope", buffered)
	}
}

func TestEnvelopeCapEnforced(t *testing.T) {
	limits := testBufferLimits()
	limits.MaxEnvelopes = 2
	g := impl.NewResponseEnvelopeGate(limits)
	reserveTestEnvelope(t, g, "env-cap-1", 1, 10)
	reserveTestEnvelope(t, g, "env-cap-2", 1, 10)
	if _, err := g.ReserveEnvelope("env-cap-3", 1, 10); !errors.Is(err, impl.ErrEnvelopeCap) {
		t.Fatalf("over envelope capacity error = %v, want ErrEnvelopeCap", err)
	}
	if _, err := g.DetachPeer("env-cap-1"); err != nil {
		t.Fatalf("DetachPeer failed: %v", err)
	}
	if _, err := g.ReleaseEnvelope("env-cap-1"); err != nil {
		t.Fatalf("ReleaseEnvelope failed: %v", err)
	}
	if _, err := g.ReserveEnvelope("env-cap-3", 1, 10); err != nil {
		t.Fatalf("ReserveEnvelope after a release failed: %v", err)
	}
	if active := g.ActiveEnvelopes(); active != 2 {
		t.Fatalf("ActiveEnvelopes = %d, want 2", active)
	}
	if stats := g.Stats(); stats.Envelopes != 3 || stats.Released != 1 {
		t.Fatalf("stats = %+v, want three reservations and one release", stats)
	}
}

func TestByteCapsEnforced(t *testing.T) {
	limits := testBufferLimits()
	limits.MaxEnvelopes = 4
	limits.MaxSegmentBytes = 64
	limits.MaxEnvelopeBytes = 100
	limits.MaxBufferedBytes = 150
	g := impl.NewResponseEnvelopeGate(limits)
	reserveTestEnvelope(t, g, "env-b1", 4, 50)
	if _, err := g.ReserveEnvelope("env-b2", 4, 200); !errors.Is(err, impl.ErrEnvelopeBytesCap) {
		t.Fatalf("over envelope byte budget error = %v, want ErrEnvelopeBytesCap", err)
	}
	if _, err := g.AppendSegment("env-b1", 1, bytes.Repeat([]byte("x"), 65)); !errors.Is(err, impl.ErrSegmentBytesCap) {
		t.Fatalf("over segment byte budget error = %v, want ErrSegmentBytesCap", err)
	}
	appendTestSegment(t, g, "env-b1", 1, 60)
	if _, err := g.AppendSegment("env-b1", 2, bytes.Repeat([]byte("x"), 60)); !errors.Is(err, impl.ErrEnvelopeBytesCap) {
		t.Fatalf("append over the declared envelope bytes error = %v, want ErrEnvelopeBytesCap", err)
	}
	envelope, ok := g.EnvelopeOf("env-b1")
	if !ok || envelope.BodyBytes != 60 {
		t.Fatalf("envelope = %+v/%v, want the accepted 60 bytes", envelope, ok)
	}
	reserveTestEnvelope(t, g, "env-b3", 1, 100)
	if _, err := g.AppendSegment("env-b3", 1, bytes.Repeat([]byte("x"), 100)); !errors.Is(err, impl.ErrBufferCap) {
		t.Fatalf("append over the shared buffer budget error = %v, want ErrBufferCap", err)
	}
	appendTestSegment(t, g, "env-b3", 1, 64)
	if buffered := g.BufferedBytes(); buffered != 124 {
		t.Fatalf("BufferedBytes = %d, want the 124 buffered bytes", buffered)
	}
	if stats := g.Stats(); stats.Rejected != 4 {
		t.Fatalf("stats = %+v, want four rejected operations", stats)
	}
}

func TestExportBufferRoundTrips(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	reserveTestEnvelope(t, g, "env-s1", 2, 120)
	appendTestSegment(t, g, "env-s1", 1, 80)
	appendTestSegment(t, g, "env-s1", 2, 40)
	sealTestEnvelope(t, g, "env-s1")
	publishTestEnvelope(t, g, "env-s1")
	if _, err := g.PullSegment("env-s1"); err != nil {
		t.Fatalf("PullSegment failed: %v", err)
	}
	if _, err := g.AckSegment("env-s1", 1); err != nil {
		t.Fatalf("AckSegment failed: %v", err)
	}
	reserveTestEnvelope(t, g, "env-s2", 1, 30)
	appendTestSegment(t, g, "env-s2", 1, 30)
	sealTestEnvelope(t, g, "env-s2")
	if _, err := g.DetachPeer("env-s2"); err != nil {
		t.Fatalf("DetachPeer failed: %v", err)
	}
	seq := g.Sequence()
	data, err := g.ExportBuffer()
	if err != nil {
		t.Fatalf("ExportBuffer failed: %v", err)
	}
	restored := impl.NewResponseEnvelopeGate(testBufferLimits())
	if err := restored.LoadBuffer(data); err != nil {
		t.Fatalf("LoadBuffer failed: %v", err)
	}
	if got := restored.Sequence(); got != seq {
		t.Fatalf("restored sequence = %d, want %d", got, seq)
	}
	restoredEnvelope, ok := restored.EnvelopeOf("env-s1")
	if !ok || restoredEnvelope.State != impl.EnvelopePublished || restoredEnvelope.Acked != 1 {
		t.Fatalf("restored envelope = %+v/%v, want the published envelope with one ack", restoredEnvelope, ok)
	}
	if stored, ok := restored.SegmentOf("env-s1", 1); !ok || !stored.Acked {
		t.Fatalf("restored segment 1 = %+v/%v, want it acknowledged", stored, ok)
	}
	cursor, ok := restored.CursorOf("env-s1")
	if !ok || cursor.Acked != 1 || cursor.Next != 2 || cursor.RemainingBytes != 40 {
		t.Fatalf("restored cursor = %+v/%v, want one ack and 40 bytes left", cursor, ok)
	}
	if _, ok := restored.ManifestOf("env-s1"); !ok {
		t.Fatal("restored manifest is missing")
	}
	if _, ok := restored.DigestOf("env-s1"); !ok {
		t.Fatal("restored digest is missing")
	}
	next, err := restored.PullSegment("env-s1")
	if err != nil {
		t.Fatalf("PullSegment after restore failed: %v", err)
	}
	if next.Seq != 2 || next.Bytes != 40 {
		t.Fatalf("next segment = %+v, want 40 bytes at sequence 2", next)
	}
	if _, err := restored.AckSegment("env-s1", 2); err != nil {
		t.Fatalf("AckSegment after restore failed: %v", err)
	}
	quarantined, ok := restored.EnvelopeOf("env-s2")
	if !ok || quarantined.State != impl.EnvelopeQuarantined || !quarantined.PeerGone {
		t.Fatalf("restored envelope 2 = %+v/%v, want the quarantined envelope", quarantined, ok)
	}
	if _, err := restored.AppendSegment("env-s1", 3, []byte("x")); !errors.Is(err, impl.ErrEnvelopeDrained) {
		t.Fatalf("append after restored drain error = %v, want ErrEnvelopeDrained", err)
	}
	if stats := restored.Stats(); stats.Published != 1 || stats.Drained != 1 || stats.Quarantined != 1 {
		t.Fatalf("restored stats = %+v, want one published, one drained and one quarantined envelope", stats)
	}
}

func TestLoadBufferRejectsMalformedExport(t *testing.T) {
	g := impl.NewResponseEnvelopeGate(testBufferLimits())
	reserveTestEnvelope(t, g, "env-v", 1, 60)
	appendTestSegment(t, g, "env-v", 1, 60)
	data, err := g.ExportBuffer()
	if err != nil {
		t.Fatalf("ExportBuffer failed: %v", err)
	}
	if err := g.LoadBuffer(nil); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("nil export error = %v, want ErrBadExport", err)
	}
	if err := g.LoadBuffer(data[:len(data)/2]); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("truncated export error = %v, want ErrBadExport", err)
	}
	if err := g.LoadBuffer([]byte("{not-a-buffer-export")); !errors.Is(err, impl.ErrBadExport) {
		t.Fatalf("garbage export error = %v, want ErrBadExport", err)
	}
	envelope, ok := g.EnvelopeOf("env-v")
	if !ok || envelope.State != impl.EnvelopeAssembling || envelope.BodyBytes != 60 {
		t.Fatalf("envelope after rejected loads = %+v/%v, want the untouched assembling envelope", envelope, ok)
	}
	if buffered := g.BufferedBytes(); buffered != 60 {
		t.Fatalf("BufferedBytes = %d, want 60", buffered)
	}
}

func TestConcurrentDistinctEnvelopesPublish(t *testing.T) {
	limits := testBufferLimits()
	limits.MaxEnvelopes = 16
	g := impl.NewResponseEnvelopeGate(limits)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("env-c%02d", i)
			if _, err := g.ReserveEnvelope(id, 1, 10); err != nil {
				errs[i] = err
				return
			}
			if _, err := g.AppendSegment(id, 1, bytes.Repeat([]byte("x"), 10)); err != nil {
				errs[i] = err
				return
			}
			if _, err := g.SealManifest(id); err != nil {
				errs[i] = err
				return
			}
			_, errs[i] = g.PublishEnvelope(id)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("envelope %d failed: %v", i, err)
		}
	}
	if active := g.ActiveEnvelopes(); active != workers {
		t.Fatalf("ActiveEnvelopes = %d, want %d", active, workers)
	}
	if stats := g.Stats(); stats.Published != workers || stats.BufferedBytes != int64(workers*10) {
		t.Fatalf("stats = %+v, want %d published envelopes holding 10 bytes each", stats, workers)
	}
	for i := 0; i < workers; i++ {
		id := fmt.Sprintf("env-c%02d", i)
		envelope, ok := g.EnvelopeOf(id)
		if !ok || envelope.State != impl.EnvelopePublished || envelope.BodyBytes != 10 {
			t.Fatalf("envelope %q = %+v/%v, want the published 10-byte envelope", id, envelope, ok)
		}
	}
}

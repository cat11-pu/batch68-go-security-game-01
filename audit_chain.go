package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
)

var (
	entryDomain   = []byte("audit-entry-v1\x00")
	segmentDomain = []byte("audit-segment-v1\x00")
	alertDomain   = []byte("audit-alert-v1\x00")
)

func writeUint64(h hash.Hash, value uint64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], value)
	h.Write(buf[:])
}

func writeString(h hash.Hash, value string) {
	writeUint64(h, uint64(len(value)))
	h.Write([]byte(value))
}

func entryDigest(view EntryView, payloadHash, previous [32]byte) [32]byte {
	h := sha256.New()
	h.Write(entryDomain)
	writeUint64(h, view.Seq)
	writeUint64(h, view.Segment)
	writeUint64(h, view.Generation)
	writeString(h, view.Operator)
	writeString(h, view.Verb)
	writeUint64(h, uint64(view.PayloadBytes))
	h.Write(payloadHash[:])
	h.Write(previous[:])
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func segmentRootSeed(segmentID, generation uint64) [32]byte {
	h := sha256.New()
	h.Write(segmentDomain)
	writeUint64(h, segmentID)
	writeUint64(h, generation)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func segmentRootStep(previous, digest [32]byte) [32]byte {
	h := sha256.New()
	h.Write(previous[:])
	h.Write(digest[:])
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func alertEvidenceDigest(kind string, segmentID, generation uint64, evidence []byte) string {
	h := sha256.New()
	h.Write(alertDomain)
	writeString(h, kind)
	writeUint64(h, segmentID)
	writeUint64(h, generation)
	writeUint64(h, uint64(len(evidence)))
	h.Write(evidence)
	return hex.EncodeToString(h.Sum(nil))
}

func digestHex(digest [32]byte) string {
	return hex.EncodeToString(digest[:])
}

func parseDigest(value string) ([32]byte, bool) {
	var out [32]byte
	if len(value) != hex.EncodedLen(len(out)) {
		return out, false
	}
	if _, err := hex.Decode(out[:], []byte(value)); err != nil {
		return out, false
	}
	return out, true
}

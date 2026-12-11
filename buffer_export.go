package task

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/fnv"
)

const (
	exportMagic     = "RESPGATE"
	exportVersion   = byte(2)
	exportVersionV1 = byte(1)
)

// ExportBuffer exports envelopes, segments, cursors and counters. The format
// has a trailing FNV checksum so truncated or corrupted snapshots are rejected.
func (g *ResponseEnvelopeGate) ExportBuffer() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	var buffer bytes.Buffer
	buffer.Grow(4096)
	buffer.WriteString(exportMagic)
	buffer.WriteByte(exportVersion)
	writeExportU64(&buffer, g.seq)

	stats := g.stats
	writeExportU64(&buffer, uint64(stats.Envelopes))
	writeExportU64(&buffer, uint64(stats.Assembling))
	writeExportU64(&buffer, uint64(stats.Sealed))
	writeExportU64(&buffer, uint64(stats.Published))
	writeExportU64(&buffer, uint64(stats.Drained))
	writeExportU64(&buffer, uint64(stats.Quarantined))
	writeExportU64(&buffer, uint64(stats.Released))
	writeExportU64(&buffer, uint64(stats.Segments))
	writeExportI64(&buffer, stats.BodyBytes)
	writeExportI64(&buffer, stats.ForwardedBytes)
	writeExportI64(&buffer, stats.BufferedBytes)
	writeExportU64(&buffer, uint64(stats.Rejected))

	releasedIDs := make([]string, 0, len(g.released))
	for id := range g.released {
		releasedIDs = append(releasedIDs, id)
	}
	sortStrings(releasedIDs)
	writeExportU64(&buffer, uint64(len(releasedIDs)))
	for _, id := range releasedIDs {
		writeExportString(&buffer, id)
	}

	ids := make([]string, 0, len(g.envelopes))
	for id := range g.envelopes {
		ids = append(ids, id)
	}
	sortStrings(ids)
	writeExportU64(&buffer, uint64(len(ids)))

	for _, id := range ids {
		entry := g.envelopes[id]
		writeExportString(&buffer, id)
		buffer.WriteByte(encodeExportState(entry.view.State))
		writeExportU64(&buffer, uint64(entry.view.DeclaredSegments))
		writeExportI64(&buffer, entry.view.DeclaredBytes)
		writeExportU64(&buffer, uint64(entry.view.Segments))
		writeExportI64(&buffer, entry.view.BodyBytes)
		writeExportU64(&buffer, uint64(entry.view.Acked))
		writeExportBool(&buffer, entry.view.PeerGone)
		writeExportU64(&buffer, entry.view.Sequence)
		writeExportI64(&buffer, entry.checksum)
		writeExportU64(&buffer, uint64(entry.cursor))
		writeExportI64(&buffer, entry.heldBytes)
		writeExportBool(&buffer, entry.sealed)
		writeExportU64(&buffer, uint64(len(entry.segments)))

		for _, segment := range entry.segments {
			writeExportU64(&buffer, uint64(segment.seq))
			writeExportI64(&buffer, segment.bytes)
			writeExportI64(&buffer, segment.checksum)
			writeExportBool(&buffer, segment.acked)
		}
	}

	payload := buffer.Bytes()
	checksum := fnv.New64a()
	_, _ = checksum.Write(payload)
	var trailer [8]byte
	binary.LittleEndian.PutUint64(trailer[:], checksum.Sum64())
	buffer.Write(trailer[:])
	return buffer.Bytes(), nil
}

// LoadBuffer replaces the whole gate state with an export. Every record and
// cross-reference is validated before the live ledger is replaced.
func (g *ResponseEnvelopeGate) LoadBuffer(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	minimumLength := len(exportMagic) + 1 + 8
	if len(data) < minimumLength {
		return ErrBadExport
	}
	if string(data[:len(exportMagic)]) != exportMagic {
		return ErrBadExport
	}

	payloadEnd := len(data) - 8
	checksum := fnv.New64a()
	_, _ = checksum.Write(data[:payloadEnd])
	if binary.LittleEndian.Uint64(data[payloadEnd:]) != checksum.Sum64() {
		return ErrBadExport
	}

	reader := exportReader{data: data[:payloadEnd]}
	magic, err := reader.readString(len(exportMagic))
	if err != nil || magic != exportMagic {
		return fmt.Errorf("%w: invalid magic", ErrBadExport)
	}
	version, err := reader.readByte()
	if err != nil || (version != exportVersion && version != exportVersionV1) {
		return fmt.Errorf("%w: unsupported version", ErrBadExport)
	}

	sequence, err := reader.readU64()
	if err != nil {
		return fmt.Errorf("%w: sequence", ErrBadExport)
	}

	stats := BufferStats{}
	if stats.Envelopes, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: envelopes counter", ErrBadExport)
	}
	if stats.Assembling, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: assembling counter", ErrBadExport)
	}
	if stats.Sealed, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: sealed counter", ErrBadExport)
	}
	if stats.Published, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: published counter", ErrBadExport)
	}
	if stats.Drained, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: drained counter", ErrBadExport)
	}
	if stats.Quarantined, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: quarantined counter", ErrBadExport)
	}
	if stats.Released, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: released counter", ErrBadExport)
	}
	if stats.Segments, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: segments counter", ErrBadExport)
	}
	if stats.BodyBytes, err = reader.readI64(); err != nil {
		return fmt.Errorf("%w: body bytes counter", ErrBadExport)
	}
	if stats.ForwardedBytes, err = reader.readI64(); err != nil {
		return fmt.Errorf("%w: forwarded bytes counter", ErrBadExport)
	}
	if stats.BufferedBytes, err = reader.readI64(); err != nil {
		return fmt.Errorf("%w: buffered bytes counter", ErrBadExport)
	}
	if stats.Rejected, err = reader.readInt(); err != nil {
		return fmt.Errorf("%w: rejected counter", ErrBadExport)
	}

	loadedReleased := make(map[string]struct{})
	if version == exportVersion {
		releasedCount, err := reader.readInt()
		if err != nil {
			return fmt.Errorf("%w: released id count", ErrBadExport)
		}
		if releasedCount < 0 || uint64(releasedCount) > uint64(len(reader.data))/9+1 {
			return fmt.Errorf("%w: released id count exceeds export size", ErrBadExport)
		}
		loadedReleased = make(map[string]struct{}, releasedCount)
		for releasedIndex := 0; releasedIndex < releasedCount; releasedIndex++ {
			releasedID, err := reader.readString(0)
			if err != nil || releasedID == "" {
				return fmt.Errorf("%w: released envelope id", ErrBadExport)
			}
			if _, exists := loadedReleased[releasedID]; exists {
				return fmt.Errorf("%w: duplicate released envelope id", ErrBadExport)
			}
			loadedReleased[releasedID] = struct{}{}
		}
	}

	envelopeCount, err := reader.readInt()
	if err != nil {
		return fmt.Errorf("%w: envelope count", ErrBadExport)
	}
	if envelopeCount < 0 || envelopeCount > g.limits.MaxEnvelopes {
		return fmt.Errorf("%w: envelope count exceeds bounds", ErrBadExport)
	}

	loaded := make(map[string]*envelopeEntry, envelopeCount)
	var loadedBufferedBytes int64
	for envelopeIndex := 0; envelopeIndex < envelopeCount; envelopeIndex++ {
		id, err := reader.readString(0)
		if err != nil || id == "" {
			return fmt.Errorf("%w: envelope id", ErrBadExport)
		}
		stateCode, err := reader.readByte()
		if err != nil {
			return fmt.Errorf("%w: envelope state", ErrBadExport)
		}
		state, err := decodeExportState(stateCode)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBadExport, err)
		}

		entry := &envelopeEntry{view: EnvelopeView{ID: id, State: state}}
		if entry.view.DeclaredSegments, err = reader.readInt(); err != nil {
			return fmt.Errorf("%w: declared segments", ErrBadExport)
		}
		if entry.view.DeclaredBytes, err = reader.readI64(); err != nil {
			return fmt.Errorf("%w: declared bytes", ErrBadExport)
		}
		if entry.view.Segments, err = reader.readInt(); err != nil {
			return fmt.Errorf("%w: segment count", ErrBadExport)
		}
		if entry.view.BodyBytes, err = reader.readI64(); err != nil {
			return fmt.Errorf("%w: body bytes", ErrBadExport)
		}
		if entry.view.Acked, err = reader.readInt(); err != nil {
			return fmt.Errorf("%w: acked count", ErrBadExport)
		}
		if entry.view.PeerGone, err = reader.readBool(); err != nil {
			return fmt.Errorf("%w: peer gone flag", ErrBadExport)
		}
		if entry.view.Sequence, err = reader.readU64(); err != nil {
			return fmt.Errorf("%w: envelope sequence", ErrBadExport)
		}
		if entry.checksum, err = reader.readI64(); err != nil {
			return fmt.Errorf("%w: envelope checksum", ErrBadExport)
		}
		if entry.cursor, err = reader.readInt(); err != nil {
			return fmt.Errorf("%w: cursor", ErrBadExport)
		}
		if entry.heldBytes, err = reader.readI64(); err != nil {
			return fmt.Errorf("%w: held bytes", ErrBadExport)
		}
		if entry.sealed, err = reader.readBool(); err != nil {
			return fmt.Errorf("%w: sealed flag", ErrBadExport)
		}

		segmentCount, err := reader.readInt()
		if err != nil {
			return fmt.Errorf("%w: descriptor count", ErrBadExport)
		}
		if segmentCount < 0 || segmentCount > g.limits.MaxSegmentsPerEnvelope {
			return fmt.Errorf("%w: descriptor count exceeds bounds", ErrBadExport)
		}
		entry.segments = make([]segmentEntry, 0, segmentCount)
		for segmentIndex := 0; segmentIndex < segmentCount; segmentIndex++ {
			segment := segmentEntry{}
			if segment.seq, err = reader.readInt(); err != nil {
				return fmt.Errorf("%w: segment sequence", ErrBadExport)
			}
			if segment.bytes, err = reader.readI64(); err != nil {
				return fmt.Errorf("%w: segment bytes", ErrBadExport)
			}
			if segment.checksum, err = reader.readI64(); err != nil {
				return fmt.Errorf("%w: segment checksum", ErrBadExport)
			}
			if segment.acked, err = reader.readBool(); err != nil {
				return fmt.Errorf("%w: segment ack flag", ErrBadExport)
			}
			entry.segments = append(entry.segments, segment)
		}

		if _, exists := loaded[id]; exists {
			return fmt.Errorf("%w: duplicate envelope id", ErrBadExport)
		}
		if err := validateEntryLocked(id, entry); err != nil {
			return fmt.Errorf("%w: %v", ErrBadExport, err)
		}
		loaded[id] = entry
		loadedBufferedBytes += entry.heldBytes
	}

	if reader.pos != len(reader.data) {
		return fmt.Errorf("%w: trailing export bytes", ErrBadExport)
	}
	if stats.BufferedBytes != loadedBufferedBytes {
		return fmt.Errorf("%w: buffered counter does not match cursors", ErrBadExport)
	}
	if version == exportVersion {
		if stats.Envelopes != len(loaded)+len(loadedReleased) {
			return fmt.Errorf("%w: envelope counter does not match records", ErrBadExport)
		}
		if stats.Released != len(loadedReleased) {
			return fmt.Errorf("%w: released counter does not match tombstones", ErrBadExport)
		}
		for id := range loadedReleased {
			if _, exists := loaded[id]; exists {
				return fmt.Errorf("%w: released id %q is still active", ErrBadExport, id)
			}
		}
	}

	// All records are valid. Replace the live ledger atomically from the
	// caller's perspective because no error path mutates g before this point.
	g.envelopes = loaded
	g.released = loadedReleased
	g.seq = sequence
	g.stats = stats
	return nil
}

type exportReader struct {
	data []byte
	pos  int
}

func (r *exportReader) readByte() (byte, error) {
	if r.pos >= len(r.data) {
		return 0, ErrBadExport
	}
	value := r.data[r.pos]
	r.pos++
	return value, nil
}

func (r *exportReader) readU64() (uint64, error) {
	if r.pos+8 > len(r.data) {
		return 0, ErrBadExport
	}
	value := binary.LittleEndian.Uint64(r.data[r.pos:])
	r.pos += 8
	return value, nil
}

func (r *exportReader) readI64() (int64, error) {
	value, err := r.readU64()
	return int64(value), err
}

func (r *exportReader) readInt() (int, error) {
	value, err := r.readU64()
	if err != nil {
		return 0, err
	}
	if value > uint64(maxGoInt) {
		return 0, ErrBadExport
	}
	return int(value), nil
}

func (r *exportReader) readBool() (bool, error) {
	value, err := r.readByte()
	if err != nil {
		return false, err
	}
	if value != 0 && value != 1 {
		return false, ErrBadExport
	}
	return value == 1, nil
}

// readString reads a length-prefixed string. When fixedLength is positive it
// reads that many bytes without consuming a length prefix.
func (r *exportReader) readString(fixedLength int) (string, error) {
	length := fixedLength
	if fixedLength == 0 {
		value, err := r.readU64()
		if err != nil {
			return "", err
		}
		if value > uint64(maxGoInt) {
			return "", ErrBadExport
		}
		length = int(value)
	}
	if length < 0 || r.pos+length > len(r.data) {
		return "", ErrBadExport
	}
	value := string(r.data[r.pos : r.pos+length])
	r.pos += length
	return value, nil
}

func writeExportU64(buffer *bytes.Buffer, value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	buffer.Write(encoded[:])
}

func writeExportI64(buffer *bytes.Buffer, value int64) {
	writeExportU64(buffer, uint64(value))
}

func writeExportBool(buffer *bytes.Buffer, value bool) {
	if value {
		buffer.WriteByte(1)
	} else {
		buffer.WriteByte(0)
	}
}

func writeExportString(buffer *bytes.Buffer, value string) {
	writeExportU64(buffer, uint64(len(value)))
	buffer.WriteString(value)
}

func encodeExportState(state string) byte {
	switch state {
	case EnvelopeAssembling:
		return 1
	case EnvelopeSealed:
		return 2
	case EnvelopePublished:
		return 3
	case EnvelopeDrained:
		return 4
	case EnvelopeQuarantined:
		return 5
	case EnvelopeReleased:
		return 6
	default:
		return 0
	}
}

func decodeExportState(code byte) (string, error) {
	switch code {
	case 1:
		return EnvelopeAssembling, nil
	case 2:
		return EnvelopeSealed, nil
	case 3:
		return EnvelopePublished, nil
	case 4:
		return EnvelopeDrained, nil
	case 5:
		return EnvelopeQuarantined, nil
	case 6:
		return EnvelopeReleased, nil
	default:
		return "", ErrBadExport
	}
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j-1] > values[j]; j-- {
			values[j-1], values[j] = values[j], values[j-1]
		}
	}
}

const maxGoInt = int(^uint(0) >> 1)

package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"sort"
)

const (
	windowStateMagic   = "RPWSTATE"
	windowStateVersion = uint32(1)
	windowStateHeader  = 8 + 4 + 8 + 32
)

type windowStateWriter struct {
	buf []byte
}

func (w *windowStateWriter) u8(value uint8) {
	w.buf = append(w.buf, value)
}

func (w *windowStateWriter) u32(value uint32) {
	var field [4]byte
	binary.LittleEndian.PutUint32(field[:], value)
	w.buf = append(w.buf, field[:]...)
}

func (w *windowStateWriter) u64(value uint64) {
	var field [8]byte
	binary.LittleEndian.PutUint64(field[:], value)
	w.buf = append(w.buf, field[:]...)
}

func (w *windowStateWriter) str(value string) {
	w.u32(uint32(len(value)))
	w.buf = append(w.buf, value...)
}

type windowStateReader struct {
	buf []byte
	off int
	err bool
}

func (r *windowStateReader) u8() uint8 {
	if r.err || r.off+1 > len(r.buf) {
		r.err = true
		return 0
	}
	value := r.buf[r.off]
	r.off++
	return value
}

func (r *windowStateReader) u32() uint32 {
	if r.err || r.off+4 > len(r.buf) {
		r.err = true
		return 0
	}
	value := binary.LittleEndian.Uint32(r.buf[r.off : r.off+4])
	r.off += 4
	return value
}

func (r *windowStateReader) u64() uint64 {
	if r.err || r.off+8 > len(r.buf) {
		r.err = true
		return 0
	}
	value := binary.LittleEndian.Uint64(r.buf[r.off : r.off+8])
	r.off += 8
	return value
}

func (r *windowStateReader) i64() int64 {
	return int64(r.u64())
}

func (r *windowStateReader) str() string {
	length := int(r.u32())
	if r.err || length < 0 || length > len(r.buf)-r.off {
		r.err = true
		return ""
	}
	value := string(r.buf[r.off : r.off+length])
	r.off += length
	return value
}

type parsedWindowState struct {
	cfg    WindowLimits
	now    int64
	peers  map[string]*peerEntry
	stats  WindowStats
	secret [32]byte
}

// ExportWindow serializes sessions, key epochs, sequence bitmaps, window
// references and counters as an opaque byte string.
func (w *ReplayWindowLedger) ExportWindow() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	writer := &windowStateWriter{}
	writer.u64(uint64(w.cfg.MaxSessions))
	writer.u64(uint64(w.cfg.WindowWidth))
	writer.u64(uint64(w.cfg.MaxEpochs))
	writer.u64(uint64(w.cfg.MaxSkewMillis))
	writer.u64(uint64(w.cfg.MaxCompareWords))
	writer.u64(uint64(w.now))
	writer.buf = append(writer.buf, w.secret[:]...)
	writer.u64(uint64(w.stats.Accepted))
	writer.u64(uint64(w.stats.ReplayRejects))
	writer.u64(uint64(w.stats.SkewRejects))
	writer.u64(uint64(w.stats.EpochRejects))
	writer.u64(uint64(w.stats.Compared))

	names := make([]string, 0, len(w.peers))
	for peer := range w.peers {
		names = append(names, peer)
	}
	sort.Strings(names)
	writer.u32(uint32(len(names)))
	for _, peer := range names {
		entry := w.peers[peer]
		writer.str(peer)
		writer.u8(sessionStateCode(entry.view.State))
		writer.u64(entry.view.Epoch)
		writer.u64(uint64(entry.view.HighestSeq))
		writer.u64(uint64(entry.view.WindowStart))
		writer.u32(uint32(entry.view.Width))
		writer.u64(uint64(entry.view.Accepted))
		writer.u64(uint64(entry.view.Replays))
		writer.u64(uint64(entry.lastTimestamp))
		writer.u32(uint32(entry.lastCompared))
		writer.u32(uint32(len(entry.words)))
		for _, word := range entry.words {
			writer.u64(word)
		}
		writer.u32(uint32(len(entry.epochs)))
		for i := range entry.epochs {
			writer.u64(entry.epochs[i].view.Epoch)
			writer.u8(epochStateCode(entry.epochs[i].view.State))
		}
	}

	payload := writer.buf
	out := make([]byte, windowStateHeader+len(payload))
	copy(out[:len(windowStateMagic)], windowStateMagic)
	binary.LittleEndian.PutUint32(out[8:12], windowStateVersion)
	binary.LittleEndian.PutUint64(out[12:20], uint64(len(payload)))
	copy(out[windowStateHeader:], payload)
	hash := sha256.New()
	hash.Write(out[:20])
	hash.Write(payload)
	copy(out[20:windowStateHeader], hash.Sum(nil))
	return out, nil
}

// LoadWindow replaces the whole ledger state with an exported payload after
// validating all of it. A malformed payload leaves the ledger untouched.
func (w *ReplayWindowLedger) LoadWindow(data []byte) error {
	parsed, ok := decodeWindowState(data)
	if !ok {
		return ErrBadWindowState
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = parsed.cfg
	w.now = parsed.now
	w.peers = parsed.peers
	w.stats = parsed.stats
	w.secret = parsed.secret
	return nil
}

func decodeWindowState(data []byte) (*parsedWindowState, bool) {
	if len(data) < windowStateHeader {
		return nil, false
	}
	if !bytes.Equal(data[:len(windowStateMagic)], []byte(windowStateMagic)) {
		return nil, false
	}
	if binary.LittleEndian.Uint32(data[8:12]) != windowStateVersion {
		return nil, false
	}
	payloadLength := binary.LittleEndian.Uint64(data[12:20])
	if payloadLength != uint64(len(data)-windowStateHeader) {
		return nil, false
	}
	payload := data[windowStateHeader:]
	hash := sha256.New()
	hash.Write(data[:20])
	hash.Write(payload)
	if !bytes.Equal(hash.Sum(nil), data[20:windowStateHeader]) {
		return nil, false
	}

	reader := &windowStateReader{buf: payload}
	maxSessions := boundedInt(reader.u64())
	windowWidth := boundedInt(reader.u64())
	maxEpochs := boundedInt(reader.u64())
	maxSkew := boundedInt64(reader.u64())
	maxCompareWords := boundedInt(reader.u64())
	cfg := WindowLimits{
		MaxSessions:     maxSessions,
		WindowWidth:     windowWidth,
		MaxEpochs:       maxEpochs,
		MaxSkewMillis:   maxSkew,
		MaxCompareWords: maxCompareWords,
	}
	if reader.err || !validWindowLimits(cfg) {
		return nil, false
	}
	now := reader.i64()
	var secret [32]byte
	if reader.err || reader.off+len(secret) > len(reader.buf) {
		return nil, false
	}
	copy(secret[:], reader.buf[reader.off:reader.off+len(secret)])
	reader.off += len(secret)

	statsAccepted := reader.u64()
	statsReplay := reader.u64()
	statsSkew := reader.u64()
	statsEpoch := reader.u64()
	statsCompared := reader.u64()
	stats := WindowStats{
		Accepted:      boundedInt(statsAccepted),
		ReplayRejects: boundedInt(statsReplay),
		SkewRejects:   boundedInt(statsSkew),
		EpochRejects:  boundedInt(statsEpoch),
		Compared:      boundedInt(statsCompared),
	}
	sessionCount := int(reader.u32())
	if reader.err || sessionCount < 0 || sessionCount > cfg.MaxSessions {
		return nil, false
	}
	if sessionCount > (len(reader.buf)-reader.off)/32 {
		return nil, false
	}

	peers := make(map[string]*peerEntry, sessionCount)
	var acceptedTotal, replayTotal int
	for n := 0; n < sessionCount; n++ {
		peer := reader.str()
		stateCode := reader.u8()
		epoch := reader.u64()
		highest := reader.i64()
		windowStart := reader.i64()
		width := int(reader.u32())
		accepted := boundedInt(reader.u64())
		replays := boundedInt(reader.u64())
		lastTimestamp := reader.i64()
		lastCompared := int(reader.u32())
		wordLength := int(reader.u32())
		if reader.err || peer == "" || highest < 0 || accepted < 0 || replays < 0 || lastCompared < 0 {
			return nil, false
		}
		if _, exists := peers[peer]; exists {
			return nil, false
		}
		state, ok := decodeSessionState(stateCode)
		if !ok || width <= 0 || width > cfg.WindowWidth || wordCount(width) > cfg.MaxCompareWords {
			return nil, false
		}
		if lastCompared > cfg.MaxCompareWords || wordLength != wordCount(width) {
			return nil, false
		}
		if wordLength > (len(reader.buf)-reader.off)/8 {
			return nil, false
		}
		wantStart := windowStartFor(highest, width)
		if windowStart != wantStart {
			return nil, false
		}
		if (highest == 0) != (accepted == 0) {
			return nil, false
		}
		words := make([]uint64, wordLength)
		for i := range words {
			words[i] = reader.u64()
		}
		if reader.err || !validWindowBits(words, highest, windowStart, width) {
			return nil, false
		}

		epochCount := int(reader.u32())
		if reader.err || epochCount <= 0 || epochCount > cfg.MaxEpochs {
			return nil, false
		}
		if epochCount > (len(reader.buf)-reader.off)/9 {
			return nil, false
		}
		epochs := make([]epochEntry, epochCount)
		var acceptedEpoch uint64
		var previousEpoch uint64
		for i := 0; i < epochCount; i++ {
			epochNumber := reader.u64()
			epochStateCode := reader.u8()
			epochState, ok := decodeEpochState(epochStateCode)
			if !ok || epochNumber == 0 || (i > 0 && epochNumber <= previousEpoch) {
				return nil, false
			}
			if epochState == EpochAccepted {
				if acceptedEpoch != 0 {
					return nil, false
				}
				acceptedEpoch = epochNumber
			}
			previousEpoch = epochNumber
			epochs[i] = epochEntry{view: EpochView{Peer: peer, Epoch: epochNumber, State: epochState}}
		}
		if reader.err {
			return nil, false
		}
		if acceptedEpoch != 0 && epoch != acceptedEpoch {
			return nil, false
		}
		if epoch != 0 {
			found := false
			for i := range epochs {
				if epochs[i].view.Epoch == epoch {
					found = true
					break
				}
			}
			if !found {
				return nil, false
			}
		}

		peers[peer] = &peerEntry{
			view: SessionView{
				Peer:        peer,
				State:       state,
				Epoch:       epoch,
				HighestSeq:  highest,
				WindowStart: windowStart,
				Width:       width,
				Accepted:    accepted,
				Replays:     replays,
			},
			epochs:        epochs,
			words:         words,
			lastTimestamp: lastTimestamp,
			lastCompared:  lastCompared,
		}
		acceptedTotal += accepted
		replayTotal += replays
	}
	if reader.err || reader.off != len(reader.buf) {
		return nil, false
	}
	if stats.Accepted != acceptedTotal || stats.ReplayRejects != replayTotal {
		return nil, false
	}

	return &parsedWindowState{
		cfg:    cfg,
		now:    now,
		peers:  peers,
		stats:  stats,
		secret: secret,
	}, true
}

func validWindowBits(words []uint64, highest, start int64, width int) bool {
	if highest == 0 {
		for _, word := range words {
			if word != 0 {
				return false
			}
		}
		return true
	}
	positions := int(highest - start + 1)
	if positions <= 0 || positions > width {
		return false
	}
	for i, word := range words {
		base := i * 64
		var allowed uint64
		if base+64 <= positions {
			allowed = ^uint64(0)
		} else if base < positions {
			allowed = (uint64(1) << uint(positions-base)) - 1
		}
		if word&^allowed != 0 {
			return false
		}
	}
	top := int(highest - start)
	return words[top/64]&(uint64(1)<<uint(top%64)) != 0
}

func boundedInt(value uint64) int {
	if value > uint64(^uint(0)>>1) || value > 1<<31-1 {
		return -1
	}
	return int(value)
}

func boundedInt64(value uint64) int64 {
	if value > uint64(^uint64(0)>>1) {
		return -1
	}
	return int64(value)
}

func sessionStateCode(state string) uint8 {
	switch state {
	case SessionOpened:
		return 1
	case SessionEstablished:
		return 2
	case SessionDraining:
		return 3
	case SessionClosed:
		return 4
	default:
		return 0
	}
}

func decodeSessionState(code uint8) (string, bool) {
	switch code {
	case 1:
		return SessionOpened, true
	case 2:
		return SessionEstablished, true
	case 3:
		return SessionDraining, true
	case 4:
		return SessionClosed, true
	default:
		return "", false
	}
}

func epochStateCode(state string) uint8 {
	switch state {
	case EpochOffered:
		return 1
	case EpochAccepted:
		return 2
	case EpochRetired:
		return 3
	default:
		return 0
	}
}

func decodeEpochState(code uint8) (string, bool) {
	switch code {
	case 1:
		return EpochOffered, true
	case 2:
		return EpochAccepted, true
	case 3:
		return EpochRetired, true
	default:
		return "", false
	}
}

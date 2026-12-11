package task

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"io"
	"math"
	"sort"
)

const (
	ledgerMagic       = "ICL1"
	ledgerHeaderBytes = len(ledgerMagic) + sha256.Size
	maxComparedFrames = 16
	ratioInfSentinel  = math.MaxFloat64
)

// ChargeFrame charges one decompressed frame of a connection against its
// prepaid credit and the shared plaintext pool. The frame must match the
// current epoch, fit the per-frame plaintext cap and keep the windowed ratio
// inside the limit once the warmup wire volume has been reached.
func (l *InflateCreditLedger) ChargeFrame(connID string, epoch uint64, wireBytes, plainBytes int64) (FrameReceipt, error) {
	if connID == "" || wireBytes < 0 || plainBytes <= 0 {
		l.mu.Lock()
		l.stats.Rejected++
		l.mu.Unlock()
		return FrameReceipt{}, ErrInvalidArgument
	}

	l.mu.RLock()
	conn, ok := l.conns[connID]
	l.mu.RUnlock()
	if !ok {
		l.mu.Lock()
		l.stats.Rejected++
		l.mu.Unlock()
		return FrameReceipt{}, ErrConnUnknown
	}

	// A connection delivers frames in order. Refuse overlapping charge calls
	// for the same connection instead of serialising a duplicate attempt and
	// charging the same logical frame twice.
	if !conn.chargeMu.TryLock() {
		l.mu.Lock()
		l.stats.OrdinalRejects++
		l.stats.Rejected++
		l.mu.Unlock()
		return FrameReceipt{}, ErrFrameOrdinal
	}
	defer conn.chargeMu.Unlock()

	l.mu.Lock()
	defer l.mu.Unlock()

	// LoadLedger may have replaced the map while this call was queued.
	if l.conns[connID] != conn {
		l.stats.Rejected++
		return FrameReceipt{}, ErrConnUnknown
	}

	switch conn.view.State {
	case ConnSuspended:
		l.stats.Rejected++
		return FrameReceipt{}, ErrConnSuspended
	case ConnClosed:
		l.stats.Rejected++
		return FrameReceipt{}, ErrConnClosed
	case ConnAborted:
		l.stats.Rejected++
		return FrameReceipt{}, ErrConnAborted
	}
	if epoch != conn.view.Epoch {
		l.stats.EpochRejects++
		l.stats.Rejected++
		return FrameReceipt{}, ErrStaleEpoch
	}
	if plainBytes > l.limits.MaxFramePlain {
		l.stats.FrameRejects++
		l.stats.Rejected++
		return FrameReceipt{}, ErrFrameCap
	}
	if wireBytes > math.MaxInt64-conn.view.Wire || wireBytes > math.MaxInt64-conn.windowWire ||
		plainBytes > math.MaxInt64-conn.view.Plain || plainBytes > math.MaxInt64-conn.view.Spent ||
		plainBytes > math.MaxInt64-conn.windowPlain {
		l.stats.Rejected++
		return FrameReceipt{}, ErrInvalidArgument
	}

	windowWire := conn.windowWire + wireBytes
	windowPlain := conn.windowPlain + plainBytes
	ratio := ratioOf(windowPlain, windowWire)

	if conn.view.Wire+wireBytes >= l.limits.RatioWarmupBytes &&
		ratioExceeds(windowPlain, windowWire, l.limits.MaxRatio) {
		conn.view.State = ConnSuspended
		l.stats.RatioRejects++
		l.stats.Rejected++
		return FrameReceipt{}, ErrRatioExceeded
	}

	covered := plainBytes
	if covered > conn.view.Reserved {
		covered = conn.view.Reserved
	}
	topUp := plainBytes - covered
	if topUp > l.remaining {
		l.stats.BudgetRejects++
		l.stats.Rejected++
		return FrameReceipt{}, ErrQuotaExhausted
	}

	conn.view.Reserved -= covered
	l.remaining -= topUp
	l.stats.ReservedBytes += topUp
	conn.view.Spent += plainBytes
	conn.view.Wire += wireBytes
	conn.view.Plain += plainBytes
	conn.view.Frames++
	conn.view.Ratio = ratio
	conn.windowWire = windowWire
	conn.windowPlain = windowPlain
	conn.totalFrames++

	receipt := FrameReceipt{
		ConnID:      connID,
		FrameNo:     conn.view.Frames,
		Epoch:       conn.view.Epoch,
		WireBytes:   wireBytes,
		PlainBytes:  plainBytes,
		TotalWire:   conn.view.Wire,
		TotalPlain:  conn.view.Plain,
		WindowRatio: ratio,
		Compared:    1,
	}
	conn.frames = append(conn.frames, receipt)

	l.stats.Frames++
	l.stats.WireBytes += wireBytes
	l.stats.PlainBytes += plainBytes
	return receipt, nil
}

// ConnOf returns the public view of one connection.
func (l *InflateCreditLedger) ConnOf(connID string) (ConnView, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	conn, ok := l.conns[connID]
	if !ok {
		return ConnView{}, false
	}
	return conn.view, true
}

// ConnIDs lists every connection known to the gate in identifier order.
func (l *InflateCreditLedger) ConnIDs() []string {
	l.mu.RLock()
	ids := make([]string, 0, len(l.conns))
	for id := range l.conns {
		ids = append(ids, id)
	}
	l.mu.RUnlock()
	sort.Strings(ids)
	return ids
}

// ActiveConnections reports how many connections are streaming or suspended.
func (l *InflateCreditLedger) ActiveConnections() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return int(l.stats.Open)
}

// RemainingQuota reports how much plaintext credit is still unreserved.
func (l *InflateCreditLedger) RemainingQuota() int64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.remaining
}

// ReservedOf reports the unspent prepaid credit of one connection.
func (l *InflateCreditLedger) ReservedOf(connID string) int64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if conn, ok := l.conns[connID]; ok {
		return conn.view.Reserved
	}
	return 0
}

// PlainOf reports the plaintext bytes charged to one connection across all
// epochs.
func (l *InflateCreditLedger) PlainOf(connID string) int64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if conn, ok := l.conns[connID]; ok {
		return conn.view.Plain
	}
	return 0
}

// WireOf reports the wire bytes consumed by one connection across all epochs.
func (l *InflateCreditLedger) WireOf(connID string) int64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if conn, ok := l.conns[connID]; ok {
		return conn.view.Wire
	}
	return 0
}

// EpochOf reports the current epoch of one connection.
func (l *InflateCreditLedger) EpochOf(connID string) uint64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if conn, ok := l.conns[connID]; ok {
		return conn.view.Epoch
	}
	return 0
}

// FrameCount reports how many frames one connection accepted under its current
// epoch.
func (l *InflateCreditLedger) FrameCount(connID string) int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if conn, ok := l.conns[connID]; ok {
		return len(conn.frames)
	}
	return 0
}

// FrameAt returns one frame receipt of the current epoch.
func (l *InflateCreditLedger) FrameAt(connID string, frameNo int) (FrameReceipt, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	conn, ok := l.conns[connID]
	if !ok || frameNo <= 0 || frameNo > len(conn.frames) {
		return FrameReceipt{}, false
	}
	return conn.frames[frameNo-1], true
}

// FrameLedgerOf lists the frame receipts of the current epoch in ordinal
// order.
func (l *InflateCreditLedger) FrameLedgerOf(connID string) []FrameReceipt {
	l.mu.RLock()
	defer l.mu.RUnlock()
	conn, ok := l.conns[connID]
	if !ok || len(conn.frames) == 0 {
		return nil
	}
	return append([]FrameReceipt(nil), conn.frames...)
}

// ReasonOf reports why one connection was aborted.
func (l *InflateCreditLedger) ReasonOf(connID string) string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if conn, ok := l.conns[connID]; ok {
		return conn.view.Reason
	}
	return ""
}

// Stats reports the counters of the gate.
func (l *InflateCreditLedger) Stats() ChargeStats {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.stats
}

// ExportLedger seals connections, epochs, reservations, frame receipts and
// counters into an opaque payload.
func (l *InflateCreditLedger) ExportLedger() ([]byte, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	ids := make([]string, 0, len(l.conns))
	for id := range l.conns {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	snap := ledgerSnapshot{
		Limits:    l.limits,
		Epoch:     l.epoch,
		Rotated:   l.rotated,
		Remaining: l.remaining,
		Conns:     make([]connSnapshot, 0, len(ids)),
		Stats:     l.stats,
	}
	for _, id := range ids {
		conn := l.conns[id]
		var frames []FrameReceipt
		if len(conn.frames) != 0 {
			frames = append([]FrameReceipt(nil), conn.frames...)
		}
		snap.Conns = append(snap.Conns, connSnapshot{
			View:        conn.view,
			WindowWire:  conn.windowWire,
			WindowPlain: conn.windowPlain,
			Frames:      frames,
			TotalFrames: conn.totalFrames,
		})
	}

	body, err := marshalLedgerSnapshot(snap)
	if err != nil {
		return nil, err
	}
	payload := make([]byte, ledgerHeaderBytes+len(body))
	copy(payload, ledgerMagic)
	sum := sha256.Sum256(body)
	copy(payload[len(ledgerMagic):], sum[:])
	copy(payload[ledgerHeaderBytes:], body)
	return payload, nil
}

// LoadLedger replaces the whole gate with a payload after validating it. A
// malformed payload leaves the gate untouched.
func (l *InflateCreditLedger) LoadLedger(data []byte) error {
	snap, err := unsealLedger(data)
	if err != nil {
		return ErrBadLedger
	}
	conns, err := validateLedgerSnapshot(snap)
	if err != nil {
		return ErrBadLedger
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.limits = snap.Limits
	l.epoch = snap.Epoch
	l.rotated = snap.Rotated
	l.remaining = snap.Remaining
	l.conns = conns
	l.stats = snap.Stats
	return nil
}

// ledgerSnapshot is the internal form sealed inside the opaque payload. It
// carries epochs, reservations, frame receipts and counters so a resumed gate
// continues at the same accounting point.
type ledgerSnapshot struct {
	Limits    BudgetLimits
	Epoch     uint64
	Rotated   bool
	Remaining int64
	Conns     []connSnapshot
	Stats     ChargeStats
}

// connSnapshot is the serialized state of one connection.
type connSnapshot struct {
	View        ConnView
	WindowWire  int64
	WindowPlain int64
	Frames      []FrameReceipt
	TotalFrames int64
}

// marshalLedgerSnapshot encodes the payload that ExportLedger seals.
func marshalLedgerSnapshot(snap ledgerSnapshot) ([]byte, error) {
	safe := snap
	safe.Conns = make([]connSnapshot, len(snap.Conns))
	copy(safe.Conns, snap.Conns)
	for i := range safe.Conns {
		conn := &safe.Conns[i]
		conn.View.Ratio = finiteRatio(conn.View.Ratio)
		if conn.Frames != nil {
			conn.Frames = append([]FrameReceipt(nil), conn.Frames...)
		}
		for j := range conn.Frames {
			conn.Frames[j].WindowRatio = finiteRatio(conn.Frames[j].WindowRatio)
		}
	}
	return json.Marshal(safe)
}

func unsealLedger(data []byte) (ledgerSnapshot, error) {
	if len(data) < ledgerHeaderBytes || string(data[:len(ledgerMagic)]) != ledgerMagic {
		return ledgerSnapshot{}, ErrBadLedger
	}
	body := data[ledgerHeaderBytes:]
	got := data[len(ledgerMagic):ledgerHeaderBytes]
	want := sha256.Sum256(body)
	if subtle.ConstantTimeCompare(got, want[:]) != 1 {
		return ledgerSnapshot{}, ErrBadLedger
	}
	var snap ledgerSnapshot
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ledgerSnapshot{}, ErrBadLedger
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return ledgerSnapshot{}, ErrBadLedger
	}
	hydrateSnapshotRatios(&snap)
	return snap, nil
}

func validateLedgerSnapshot(snap ledgerSnapshot) (map[string]*connEntry, error) {
	if !validBudgetLimits(snap.Limits) || snap.Epoch == 0 || snap.Remaining < 0 || snap.Remaining > snap.Limits.GlobalPlainBytes {
		return nil, ErrBadLedger
	}
	if !snap.Rotated && snap.Epoch != 1 {
		return nil, ErrBadLedger
	}
	conns := make(map[string]*connEntry, len(snap.Conns))
	active := 0
	allocated := int64(0)
	var totalFrames, totalPlain, totalWire int64
	for _, serialized := range snap.Conns {
		view := serialized.View
		if view.ConnID == "" || !supportedEncoding(view.Encoding) || !validConnState(view.State) {
			return nil, ErrBadLedger
		}
		if view.Epoch == 0 || (snap.Rotated && view.Epoch >= snap.Epoch) || (!snap.Rotated && view.Epoch != 1) {
			return nil, ErrBadLedger
		}
		if view.Reserved < 0 || view.Spent < 0 || view.Wire < 0 || view.Plain < 0 || view.Spent != view.Plain {
			return nil, ErrBadLedger
		}
		if math.IsNaN(view.Ratio) || view.Ratio < 0 ||
			(math.IsInf(view.Ratio, 0) && !(serialized.WindowWire == 0 && serialized.WindowPlain > 0)) {
			return nil, ErrBadLedger
		}
		if _, exists := conns[view.ConnID]; exists {
			return nil, ErrBadLedger
		}
		if view.Frames != len(serialized.Frames) || serialized.WindowWire < 0 || serialized.WindowPlain < 0 {
			return nil, ErrBadLedger
		}
		if serialized.TotalFrames < int64(len(serialized.Frames)) || serialized.TotalFrames < 0 {
			return nil, ErrBadLedger
		}
		if !activeState(view.State) && view.Reserved != 0 {
			return nil, ErrBadLedger
		}

		var previousWire, previousPlain, windowWire, windowPlain int64
		for i, frame := range serialized.Frames {
			if frame.ConnID != view.ConnID || frame.Epoch != view.Epoch || frame.FrameNo != i+1 {
				return nil, ErrBadLedger
			}
			if frame.WireBytes < 0 || frame.PlainBytes <= 0 {
				return nil, ErrBadLedger
			}
			if i == 0 {
				previousWire = frame.TotalWire - frame.WireBytes
				previousPlain = frame.TotalPlain - frame.PlainBytes
				if previousWire < 0 || previousPlain < 0 {
					return nil, ErrBadLedger
				}
				previousWire += frame.WireBytes
				previousPlain += frame.PlainBytes
			} else {
				if frame.WireBytes > math.MaxInt64-previousWire || frame.PlainBytes > math.MaxInt64-previousPlain {
					return nil, ErrBadLedger
				}
				previousWire += frame.WireBytes
				previousPlain += frame.PlainBytes
			}
			if frame.TotalWire != previousWire || frame.TotalPlain != previousPlain {
				return nil, ErrBadLedger
			}
			if frame.Compared <= 0 || frame.Compared > maxComparedFrames || math.IsNaN(frame.WindowRatio) || frame.WindowRatio < 0 {
				return nil, ErrBadLedger
			}
			windowWire += frame.WireBytes
			windowPlain += frame.PlainBytes
			wantRatio := ratioOf(windowPlain, windowWire)
			if frame.WindowRatio != wantRatio {
				return nil, ErrBadLedger
			}
		}

		if len(serialized.Frames) == 0 {
			if serialized.WindowWire != 0 || serialized.WindowPlain != 0 || view.Ratio != 0 {
				return nil, ErrBadLedger
			}
		} else {
			last := serialized.Frames[len(serialized.Frames)-1]
			if last.TotalWire != view.Wire || last.TotalPlain != view.Plain {
				return nil, ErrBadLedger
			}
			if windowWire != serialized.WindowWire || windowPlain != serialized.WindowPlain {
				return nil, ErrBadLedger
			}
			if last.WindowRatio != view.Ratio {
				return nil, ErrBadLedger
			}
		}

		if activeState(view.State) {
			active++
			if view.Reserved > math.MaxInt64-view.Spent {
				return nil, ErrBadLedger
			}
			allocated += view.Reserved + view.Spent
		}
		if serialized.TotalFrames > math.MaxInt64-totalFrames || view.Plain > math.MaxInt64-totalPlain || view.Wire > math.MaxInt64-totalWire {
			return nil, ErrBadLedger
		}
		totalFrames += serialized.TotalFrames
		totalPlain += view.Plain
		totalWire += view.Wire
		conns[view.ConnID] = &connEntry{
			view:        view,
			windowWire:  serialized.WindowWire,
			windowPlain: serialized.WindowPlain,
			frames:      append([]FrameReceipt(nil), serialized.Frames...),
			totalFrames: serialized.TotalFrames,
		}
	}
	if active > snap.Limits.MaxConnections || allocated > snap.Limits.GlobalPlainBytes {
		return nil, ErrBadLedger
	}
	if snap.Remaining != snap.Limits.GlobalPlainBytes-allocated {
		return nil, ErrBadLedger
	}
	if snap.Stats.Open != int64(active) || statsNegative(snap.Stats) {
		return nil, ErrBadLedger
	}
	if snap.Stats.ReleasedBytes > snap.Stats.ReservedBytes {
		return nil, ErrBadLedger
	}
	if snap.Stats.Opened != snap.Stats.Open+snap.Stats.Closed+snap.Stats.Aborted {
		return nil, ErrBadLedger
	}
	if snap.Stats.Frames != totalFrames || snap.Stats.PlainBytes != totalPlain || snap.Stats.WireBytes != totalWire {
		return nil, ErrBadLedger
	}
	if snap.Stats.ReservedBytes != snap.Stats.ReleasedBytes+allocated {
		return nil, ErrBadLedger
	}
	return conns, nil
}

func validConnState(state string) bool {
	switch state {
	case ConnStreaming, ConnSuspended, ConnClosed, ConnAborted:
		return true
	default:
		return false
	}
}

func statsNegative(stats ChargeStats) bool {
	return stats.Open < 0 || stats.Opened < 0 || stats.Closed < 0 || stats.Aborted < 0 ||
		stats.Renegotiated < 0 || stats.Frames < 0 || stats.WireBytes < 0 || stats.PlainBytes < 0 ||
		stats.ReservedBytes < 0 || stats.ReleasedBytes < 0 || stats.RatioRejects < 0 ||
		stats.FrameRejects < 0 || stats.BudgetRejects < 0 || stats.EpochRejects < 0 ||
		stats.OrdinalRejects < 0 || stats.Rejected < 0
}

func ratioOf(plain, wire int64) float64 {
	if wire == 0 {
		if plain == 0 {
			return 0
		}
		return math.Inf(1)
	}
	return float64(plain) / float64(wire)
}

func finiteRatio(ratio float64) float64 {
	if math.IsInf(ratio, 0) {
		return ratioInfSentinel
	}
	return ratio
}

func hydrateSnapshotRatios(snap *ledgerSnapshot) {
	for i := range snap.Conns {
		conn := &snap.Conns[i]
		if conn.View.Ratio == ratioInfSentinel {
			conn.View.Ratio = math.Inf(1)
		}
		for j := range conn.Frames {
			if conn.Frames[j].WindowRatio == ratioInfSentinel {
				conn.Frames[j].WindowRatio = math.Inf(1)
			}
		}
	}
}

func ratioExceeds(plain, wire int64, maxRatio int) bool {
	if wire <= 0 {
		return plain > 0
	}
	quotient := plain / wire
	if quotient > int64(maxRatio) {
		return true
	}
	return quotient == int64(maxRatio) && plain%wire != 0
}

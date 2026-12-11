package task

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/bits"
)

const (
	snapshotMagic   = "FGRFRAG1"
	snapshotVersion = uint16(1)
	maxSnapshotInt  = int(^uint(0) >> 1)
)

type snapshotData struct {
	cfg          Config
	generation   uint64
	revision     uint64
	nextPlan     uint64
	buffered     int
	missingTotal int
	stats        Stats
	lastMsg      MessageView
	lastPush     PushReceipt
	lastDelivery DeliveryReceipt
	lastExpire   ExpireReport
	messages     map[string]*messageRow
	delivered    map[string]DeliveryView
}

func bitmapPopCount(row *messageRow) int {
	total := 0
	for _, word := range row.bitmap {
		total += bits.OnesCount64(word)
	}
	return total
}

type snapshotEncoder struct {
	buf bytes.Buffer
}

func (e *snapshotEncoder) u16(value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	_, _ = e.buf.Write(encoded[:])
}

func (e *snapshotEncoder) u32(value uint32) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], value)
	_, _ = e.buf.Write(encoded[:])
}

func (e *snapshotEncoder) u64(value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	_, _ = e.buf.Write(encoded[:])
}

func (e *snapshotEncoder) i64(value int64) {
	e.u64(uint64(value))
}

func (e *snapshotEncoder) stringValue(value string) {
	e.u32(uint32(len(value)))
	_, _ = e.buf.WriteString(value)
}

func (e *snapshotEncoder) boolValue(value bool) {
	if value {
		_ = e.buf.WriteByte(1)
	} else {
		_ = e.buf.WriteByte(0)
	}
}

func writeSnapshotConfig(e *snapshotEncoder, cfg Config) {
	e.i64(int64(cfg.MaxMessages))
	e.i64(int64(cfg.MaxFragments))
	e.i64(int64(cfg.MaxPending))
	e.i64(int64(cfg.MaxDelivered))
	e.i64(int64(cfg.MaxScan))
}

func writeMessageViewSnapshot(e *snapshotEncoder, view MessageView) {
	e.stringValue(view.Message)
	e.i64(int64(view.Count))
	e.i64(int64(view.Fragments))
	e.i64(int64(view.Missing))
	e.boolValue(view.Delivered)
	e.u64(view.Generation)
	e.u64(view.Revision)
}

func writePushReceiptSnapshot(e *snapshotEncoder, receipt PushReceipt) {
	e.stringValue(receipt.Message)
	e.i64(int64(receipt.Index))
	e.i64(int64(receipt.Fragments))
	e.i64(int64(receipt.Missing))
	e.u64(receipt.Generation)
	e.i64(int64(receipt.Scanned))
	e.u64(receipt.Revision)
}

func writeDeliveryReceiptSnapshot(e *snapshotEncoder, receipt DeliveryReceipt) {
	e.u64(receipt.ID)
	e.stringValue(receipt.Message)
	e.i64(int64(receipt.Count))
	e.i64(int64(receipt.Bytes))
	e.i64(int64(receipt.Delivered))
	e.u64(receipt.Generation)
	e.i64(int64(receipt.Scanned))
	e.u64(receipt.Revision)
}

func writeExpireReportSnapshot(e *snapshotEncoder, report ExpireReport) {
	e.stringValue(report.Message)
	e.i64(int64(report.Count))
	e.i64(int64(report.Fragments))
	e.i64(int64(report.Buffered))
	e.u64(report.Generation)
	e.i64(int64(report.Scanned))
	e.u64(report.Revision)
}

// Snapshot exports the table, delivered records, generation and counters as
// an opaque checksummed payload. Open plans are intentionally omitted.
func (f *FragmentReassembly) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var encoder snapshotEncoder
	_, _ = encoder.buf.WriteString(snapshotMagic)
	encoder.u16(snapshotVersion)
	writeSnapshotConfig(&encoder, f.cfg)
	encoder.u64(f.generation)
	encoder.u64(f.revision)
	encoder.u64(f.nextPlan)
	encoder.i64(int64(f.buffered))
	encoder.i64(int64(f.missingTotal))

	encoder.i64(f.stats.Begins)
	encoder.i64(f.stats.Pushes)
	encoder.i64(f.stats.Plans)
	encoder.i64(f.stats.Commits)
	encoder.i64(f.stats.Aborts)
	encoder.i64(f.stats.Expires)
	encoder.i64(f.stats.Rejected)
	encoder.i64(f.stats.Restores)
	encoder.i64(int64(f.stats.Scanned))

	writeMessageViewSnapshot(&encoder, f.lastMsg)
	writePushReceiptSnapshot(&encoder, f.lastPush)
	writeDeliveryReceiptSnapshot(&encoder, f.lastDeliver)
	writeExpireReportSnapshot(&encoder, f.lastExpire)

	messageIDs := sortedStringKeys(f.messages)
	encoder.u32(uint32(len(messageIDs)))
	for _, messageID := range messageIDs {
		row := f.messages[messageID]
		encoder.stringValue(row.message)
		encoder.i64(int64(row.count))
		encoder.u64(row.generation)
		encoder.u64(row.revision)
		encoder.i64(int64(row.received))
		encoder.i64(int64(row.missing))
		encoder.u32(uint32(len(row.bitmap)))
		for _, word := range row.bitmap {
			encoder.u64(word)
		}
	}

	deliveredIDs := sortedStringKeys(f.delivered)
	encoder.u32(uint32(len(deliveredIDs)))
	for _, messageID := range deliveredIDs {
		view := f.delivered[messageID]
		encoder.stringValue(view.Message)
		encoder.i64(int64(view.Count))
		encoder.i64(int64(view.Bytes))
		encoder.u64(view.Generation)
		encoder.u64(view.Revision)
	}

	checksum := crc32.ChecksumIEEE(encoder.buf.Bytes())
	encoder.u32(checksum)
	return append([]byte(nil), encoder.buf.Bytes()...), nil
}

type snapshotReader struct {
	data []byte
	pos  int
}

func (r *snapshotReader) readBytes(size int) ([]byte, error) {
	if size < 0 || size > maxSnapshotInt || r.pos+size > len(r.data) {
		return nil, ErrSnapshot
	}
	value := r.data[r.pos : r.pos+size]
	r.pos += size
	return value, nil
}

func (r *snapshotReader) readU16() (uint16, error) {
	value, err := r.readBytes(2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(value), nil
}

func (r *snapshotReader) readU32() (uint32, error) {
	value, err := r.readBytes(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(value), nil
}

func (r *snapshotReader) readU64() (uint64, error) {
	value, err := r.readBytes(8)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(value), nil
}

func (r *snapshotReader) readI64() (int64, error) {
	value, err := r.readU64()
	return int64(value), err
}

func (r *snapshotReader) readString() (string, error) {
	size, err := r.readU32()
	if err != nil {
		return "", err
	}
	value, err := r.readBytes(int(size))
	if err != nil {
		return "", err
	}
	return string(value), nil
}

func (r *snapshotReader) readBool() (bool, error) {
	value, err := r.readBytes(1)
	if err != nil {
		return false, err
	}
	return value[0] != 0, nil
}

func readSnapshotConfig(r *snapshotReader) (Config, error) {
	maxMessages, err := r.readI64()
	if err != nil {
		return Config{}, err
	}
	maxFragments, err := r.readI64()
	if err != nil {
		return Config{}, err
	}
	maxPending, err := r.readI64()
	if err != nil {
		return Config{}, err
	}
	maxDelivered, err := r.readI64()
	if err != nil {
		return Config{}, err
	}
	maxScan, err := r.readI64()
	if err != nil {
		return Config{}, err
	}
	return Config{
		MaxMessages:  int(maxMessages),
		MaxFragments: int(maxFragments),
		MaxPending:   int(maxPending),
		MaxDelivered: int(maxDelivered),
		MaxScan:      int(maxScan),
	}, nil
}

func readMessageViewSnapshot(r *snapshotReader) (MessageView, error) {
	var view MessageView
	var err error
	if view.Message, err = r.readString(); err != nil {
		return view, err
	}
	var value int64
	if value, err = r.readI64(); err != nil {
		return view, err
	}
	view.Count = int(value)
	if value, err = r.readI64(); err != nil {
		return view, err
	}
	view.Fragments = int(value)
	if value, err = r.readI64(); err != nil {
		return view, err
	}
	view.Missing = int(value)
	if view.Delivered, err = r.readBool(); err != nil {
		return view, err
	}
	if view.Generation, err = r.readU64(); err != nil {
		return view, err
	}
	view.Revision, err = r.readU64()
	return view, err
}

func readPushReceiptSnapshot(r *snapshotReader) (PushReceipt, error) {
	var receipt PushReceipt
	var err error
	if receipt.Message, err = r.readString(); err != nil {
		return receipt, err
	}
	var value int64
	if value, err = r.readI64(); err != nil {
		return receipt, err
	}
	receipt.Index = int(value)
	if value, err = r.readI64(); err != nil {
		return receipt, err
	}
	receipt.Fragments = int(value)
	if value, err = r.readI64(); err != nil {
		return receipt, err
	}
	receipt.Missing = int(value)
	if receipt.Generation, err = r.readU64(); err != nil {
		return receipt, err
	}
	if value, err = r.readI64(); err != nil {
		return receipt, err
	}
	receipt.Scanned = int(value)
	receipt.Revision, err = r.readU64()
	return receipt, err
}

func readDeliveryReceiptSnapshot(r *snapshotReader) (DeliveryReceipt, error) {
	var receipt DeliveryReceipt
	var err error
	if receipt.ID, err = r.readU64(); err != nil {
		return receipt, err
	}
	if receipt.Message, err = r.readString(); err != nil {
		return receipt, err
	}
	var value int64
	if value, err = r.readI64(); err != nil {
		return receipt, err
	}
	receipt.Count = int(value)
	if value, err = r.readI64(); err != nil {
		return receipt, err
	}
	receipt.Bytes = int(value)
	if value, err = r.readI64(); err != nil {
		return receipt, err
	}
	receipt.Delivered = int(value)
	if receipt.Generation, err = r.readU64(); err != nil {
		return receipt, err
	}
	if value, err = r.readI64(); err != nil {
		return receipt, err
	}
	receipt.Scanned = int(value)
	receipt.Revision, err = r.readU64()
	return receipt, err
}

func readExpireReportSnapshot(r *snapshotReader) (ExpireReport, error) {
	var report ExpireReport
	var err error
	if report.Message, err = r.readString(); err != nil {
		return report, err
	}
	var value int64
	if value, err = r.readI64(); err != nil {
		return report, err
	}
	report.Count = int(value)
	if value, err = r.readI64(); err != nil {
		return report, err
	}
	report.Fragments = int(value)
	if value, err = r.readI64(); err != nil {
		return report, err
	}
	report.Buffered = int(value)
	if report.Generation, err = r.readU64(); err != nil {
		return report, err
	}
	if value, err = r.readI64(); err != nil {
		return report, err
	}
	report.Scanned = int(value)
	report.Revision, err = r.readU64()
	return report, err
}

func readDeliveryViewSnapshot(r *snapshotReader) (DeliveryView, error) {
	var view DeliveryView
	var err error
	if view.Message, err = r.readString(); err != nil {
		return view, err
	}
	var value int64
	if value, err = r.readI64(); err != nil {
		return view, err
	}
	view.Count = int(value)
	if value, err = r.readI64(); err != nil {
		return view, err
	}
	view.Bytes = int(value)
	if view.Generation, err = r.readU64(); err != nil {
		return view, err
	}
	view.Revision, err = r.readU64()
	return view, err
}

func decodeSnapshot(data []byte) (*snapshotData, error) {
	if len(data) < len(snapshotMagic)+2+4 {
		return nil, ErrSnapshot
	}
	body := data[:len(data)-4]
	checksum := binary.BigEndian.Uint32(data[len(data)-4:])
	if crc32.ChecksumIEEE(body) != checksum {
		return nil, ErrSnapshot
	}

	reader := &snapshotReader{data: body}
	magic, err := reader.readBytes(len(snapshotMagic))
	if err != nil || string(magic) != snapshotMagic {
		return nil, ErrSnapshot
	}
	version, err := reader.readU16()
	if err != nil || version != snapshotVersion {
		return nil, ErrSnapshot
	}

	snapshot := &snapshotData{}
	if snapshot.cfg, err = readSnapshotConfig(reader); err != nil || !positiveConfig(snapshot.cfg) {
		return nil, ErrSnapshot
	}
	if snapshot.generation, err = reader.readU64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.revision, err = reader.readU64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.nextPlan, err = reader.readU64(); err != nil {
		return nil, ErrSnapshot
	}
	buffered, err := reader.readI64()
	if err != nil || buffered < 0 || buffered > int64(maxSnapshotInt) {
		return nil, ErrSnapshot
	}
	snapshot.buffered = int(buffered)
	missingTotal, err := reader.readI64()
	if err != nil || missingTotal < 0 || missingTotal > int64(maxSnapshotInt) {
		return nil, ErrSnapshot
	}
	snapshot.missingTotal = int(missingTotal)

	if snapshot.stats.Begins, err = reader.readI64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.stats.Pushes, err = reader.readI64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.stats.Plans, err = reader.readI64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.stats.Commits, err = reader.readI64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.stats.Aborts, err = reader.readI64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.stats.Expires, err = reader.readI64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.stats.Rejected, err = reader.readI64(); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.stats.Restores, err = reader.readI64(); err != nil {
		return nil, ErrSnapshot
	}
	scannedTotal, err := reader.readU64()
	if err != nil || scannedTotal > uint64(maxSnapshotInt) {
		return nil, ErrSnapshot
	}
	snapshot.stats.Scanned = int(scannedTotal)

	if snapshot.lastMsg, err = readMessageViewSnapshot(reader); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.lastPush, err = readPushReceiptSnapshot(reader); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.lastDelivery, err = readDeliveryReceiptSnapshot(reader); err != nil {
		return nil, ErrSnapshot
	}
	if snapshot.lastExpire, err = readExpireReportSnapshot(reader); err != nil {
		return nil, ErrSnapshot
	}

	messageCount, err := reader.readU32()
	if err != nil || int(messageCount) > snapshot.cfg.MaxMessages {
		return nil, ErrSnapshot
	}
	snapshot.messages = make(map[string]*messageRow, messageCount)
	for remaining := int(messageCount); remaining > 0; remaining-- {
		message, err := reader.readString()
		if err != nil || message == "" {
			return nil, ErrSnapshot
		}
		countValue, err := reader.readI64()
		if err != nil || countValue <= 0 || countValue > int64(snapshot.cfg.MaxFragments) {
			return nil, ErrSnapshot
		}
		count := int(countValue)
		generation, err := reader.readU64()
		if err != nil {
			return nil, ErrSnapshot
		}
		revision, err := reader.readU64()
		if err != nil {
			return nil, ErrSnapshot
		}
		receivedValue, err := reader.readI64()
		if err != nil || receivedValue < 0 || receivedValue > countValue {
			return nil, ErrSnapshot
		}
		missingValue, err := reader.readI64()
		if err != nil || missingValue < 0 || receivedValue+missingValue != countValue {
			return nil, ErrSnapshot
		}
		wordCount, err := reader.readU32()
		if err != nil || int(wordCount) != bitmapWordCount(count) {
			return nil, ErrSnapshot
		}
		bitmap := make([]uint64, wordCount)
		for wordIndex := range bitmap {
			bitmap[wordIndex], err = reader.readU64()
			if err != nil {
				return nil, ErrSnapshot
			}
		}
		row := &messageRow{
			message:    message,
			count:      count,
			bitmap:     bitmap,
			received:   int(receivedValue),
			missing:    int(missingValue),
			generation: generation,
			revision:   revision,
		}
		if !bitmapWithinCount(row) || bitmapPopCount(row) != row.received {
			return nil, ErrSnapshot
		}
		if _, exists := snapshot.messages[message]; exists {
			return nil, ErrSnapshot
		}
		snapshot.messages[message] = row
	}

	deliveredCount, err := reader.readU32()
	if err != nil || int(deliveredCount) > snapshot.cfg.MaxDelivered {
		return nil, ErrSnapshot
	}
	snapshot.delivered = make(map[string]DeliveryView, deliveredCount)
	for remaining := int(deliveredCount); remaining > 0; remaining-- {
		view, err := readDeliveryViewSnapshot(reader)
		if err != nil || view.Message == "" || view.Count <= 0 || view.Bytes != view.Count*fragmentBytes {
			return nil, ErrSnapshot
		}
		if _, exists := snapshot.delivered[view.Message]; exists {
			return nil, ErrSnapshot
		}
		if _, exists := snapshot.messages[view.Message]; exists {
			return nil, ErrSnapshot
		}
		snapshot.delivered[view.Message] = view
	}

	if reader.pos != len(reader.data) {
		return nil, ErrSnapshot
	}
	return snapshot, nil
}

func checkTableState(cfg Config, generation uint64, revision uint64, nextPlan uint64,
	messages map[string]*messageRow, delivered map[string]DeliveryView,
	plans map[uint64]planRow, buffered int, missingTotal int) error {
	if !positiveConfig(cfg) {
		return fmt.Errorf("%w: configuration is not positive", ErrInvariant)
	}
	if len(messages) > cfg.MaxMessages || len(delivered) > cfg.MaxDelivered || len(plans) > cfg.MaxPending {
		return fmt.Errorf("%w: table count exceeds configuration", ErrInvariant)
	}

	sumBuffered := 0
	sumMissing := 0
	for key, row := range messages {
		if row == nil || row.message != key {
			return fmt.Errorf("%w: message key mismatch", ErrInvariant)
		}
		if row.count <= 0 || row.count > cfg.MaxFragments {
			return fmt.Errorf("%w: message fragment count out of bounds", ErrInvariant)
		}
		if !bitmapWithinCount(row) {
			return fmt.Errorf("%w: bitmap shape invalid for %q", ErrInvariant, key)
		}
		if bitmapPopCount(row) != row.received || row.received < 0 || row.received > row.count ||
			row.missing != row.count-row.received {
			return fmt.Errorf("%w: bitmap counters mismatch for %q", ErrInvariant, key)
		}
		if row.generation == 0 || row.generation > generation {
			return fmt.Errorf("%w: message generation invalid for %q", ErrInvariant, key)
		}
		if _, exists := delivered[key]; exists {
			return fmt.Errorf("%w: message %q is both live and delivered", ErrInvariant, key)
		}
		sumBuffered += row.received
		sumMissing += row.missing
	}
	if sumBuffered != buffered || sumMissing != missingTotal {
		return fmt.Errorf("%w: aggregate counters disagree with bitmaps", ErrInvariant)
	}

	for key, view := range delivered {
		if view.Message != key || view.Count <= 0 || view.Bytes != view.Count*fragmentBytes {
			return fmt.Errorf("%w: delivered record mismatch for %q", ErrInvariant, key)
		}
	}

	for id, plan := range plans {
		if plan.id != id {
			return fmt.Errorf("%w: plan identifier mismatch", ErrInvariant)
		}
		row, ok := messages[plan.message]
		if !ok || row.planID != id {
			return fmt.Errorf("%w: plan %d has no live message index", ErrInvariant, id)
		}
		if plan.generation != row.generation || plan.count != row.count ||
			plan.bytes != row.count*fragmentBytes || plan.scanned != row.count {
			return fmt.Errorf("%w: plan %d metadata mismatch", ErrInvariant, id)
		}
		if !isCompleteRow(row) {
			return fmt.Errorf("%w: plan %d names an incomplete bitmap", ErrInvariant, id)
		}
		if id >= nextPlan {
			return fmt.Errorf("%w: plan %d is outside identifier allocator", ErrInvariant, id)
		}
	}
	for _, row := range messages {
		if row.planID != 0 {
			plan, ok := plans[row.planID]
			if !ok || plan.message != row.message {
				return fmt.Errorf("%w: message %q has a dangling plan index", ErrInvariant, row.message)
			}
		}
	}
	if nextPlan == 0 {
		return fmt.Errorf("%w: plan allocator is invalid", ErrInvariant)
	}
	_ = revision
	return nil
}

// Restore replaces the whole table with one exported earlier. Pending plans are
// dropped and a malformed payload leaves the current table untouched.
func (f *FragmentReassembly) Restore(data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	snapshot, err := decodeSnapshot(data)
	if err != nil {
		f.stats.Rejected++
		return err
	}
	if err := checkTableState(snapshot.cfg, snapshot.generation, snapshot.revision, snapshot.nextPlan,
		snapshot.messages, snapshot.delivered, nil, snapshot.buffered, snapshot.missingTotal); err != nil {
		f.stats.Rejected++
		return fmt.Errorf("%w: %v", ErrSnapshot, err)
	}

	f.cfg = snapshot.cfg
	f.generation = snapshot.generation
	f.revision = snapshot.revision
	f.nextPlan = snapshot.nextPlan
	f.buffered = snapshot.buffered
	f.missingTotal = snapshot.missingTotal
	f.messages = snapshot.messages
	f.delivered = snapshot.delivered
	f.plans = make(map[uint64]planRow)
	f.stats = snapshot.stats
	f.stats.Restores++
	f.stats.Revision = f.revision
	f.lastMsg = snapshot.lastMsg
	f.lastPush = snapshot.lastPush
	f.lastDeliver = snapshot.lastDelivery
	f.lastExpire = snapshot.lastExpire
	return nil
}

// Validate checks bitmap, missing, delivered and plan invariants.
func (f *FragmentReassembly) Validate() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return checkTableState(f.cfg, f.generation, f.revision, f.nextPlan,
		f.messages, f.delivered, f.plans, f.buffered, f.missingTotal)
}

package task

import (
	"encoding/binary"
	"hash/crc32"
	"sort"
)

// ledgerMagic identifies an exported chroma tile ledger payload.
var ledgerMagic = [8]byte{'c', 'h', 'r', 'o', 'm', 'a', 't', 'l'}

const ledgerVersion uint32 = 1

// ledgerFrame is the fixed overhead of an export: magic(8) version(4) crc(4).
const ledgerFrame = 16

type ledgerEncoder struct {
	buf []byte
}

func (e *ledgerEncoder) u32(v uint32) {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	e.buf = append(e.buf, b[:]...)
}

func (e *ledgerEncoder) u64(v uint64) {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	e.buf = append(e.buf, b[:]...)
}

func (e *ledgerEncoder) str(v string) {
	e.u32(uint32(len(v)))
	e.buf = append(e.buf, v...)
}

func sortedPlanes(planes map[string]*planeRow) []*planeRow {
	ids := make([]string, 0, len(planes))
	for id := range planes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*planeRow, 0, len(ids))
	for _, id := range ids {
		out = append(out, planes[id])
	}
	return out
}

// ExportLedger exports the planes, claims, spans, watermarks and counters as an
// opaque byte string. The encoding is not part of the API contract.
func (l *ChromaTileLedger) ExportLedger() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	enc := &ledgerEncoder{buf: make([]byte, 0, ledgerFrame)}
	enc.buf = append(enc.buf, ledgerMagic[:]...)
	enc.u32(ledgerVersion)
	enc.u32(uint32(l.limits.MaxPlanes))
	enc.u32(uint32(l.limits.MaxClaimsPerPass))
	enc.u32(uint32(l.limits.MaxSpansPerPlane))
	enc.u32(uint32(l.limits.MaxScanPerSeal))

	enc.u64(uint64(l.stats.Planes))
	enc.u64(uint64(l.stats.Opens))
	enc.u64(uint64(l.stats.Seals))
	enc.u64(uint64(l.stats.Claims))
	enc.u64(uint64(l.stats.Abandons))
	enc.u64(uint64(l.stats.Evictions))
	enc.u64(uint64(l.stats.Rejected))
	enc.u64(uint64(l.stats.Stale))
	enc.u64(uint64(l.stats.Spans))
	enc.u64(uint64(l.stats.Tiles))
	enc.u64(uint64(l.stats.Scanned))

	enc.u32(uint32(len(l.planes)))
	for _, plane := range sortedPlanes(l.planes) {
		enc.str(plane.id)
		enc.u32(uint32(plane.cols))
		enc.u32(uint32(plane.rows))
		enc.u64(plane.openPass)
		enc.u64(plane.nextPass)
		enc.u64(plane.sealed)
		enc.u64(plane.watermark)
		enc.u64(uint64(plane.tiles))

		enc.u32(uint32(len(plane.claims)))
		for _, claim := range plane.claims {
			enc.u32(uint32(claim.Col))
			enc.u32(uint32(claim.Row))
		}
		enc.u32(uint32(len(plane.spans)))
		for _, span := range plane.spans {
			enc.u64(span.Pass)
			enc.u32(uint32(span.Row))
			enc.u32(uint32(span.StartCol))
			enc.u32(uint32(span.EndCol))
			enc.u32(uint32(span.Tiles))
		}
	}

	checksum := crc32.ChecksumIEEE(enc.buf[8:])
	enc.u32(checksum)
	return enc.buf, nil
}

type ledgerDecoder struct {
	data []byte
}

func (d *ledgerDecoder) u32() (uint32, error) {
	if len(d.data) < 4 {
		return 0, ErrBadLedger
	}
	v := binary.LittleEndian.Uint32(d.data[:4])
	d.data = d.data[4:]
	return v, nil
}

func (d *ledgerDecoder) u64() (uint64, error) {
	if len(d.data) < 8 {
		return 0, ErrBadLedger
	}
	v := binary.LittleEndian.Uint64(d.data[:8])
	d.data = d.data[8:]
	return v, nil
}

func (d *ledgerDecoder) str() (string, error) {
	n, err := d.u32()
	if err != nil || uint64(n) > uint64(len(d.data)) {
		return "", ErrBadLedger
	}
	v := string(d.data[:n])
	d.data = d.data[n:]
	return v, nil
}

// LoadLedger replaces the whole ledger state with an exported byte string after
// validating the complete payload. A malformed payload leaves the ledger
// untouched.
func (l *ChromaTileLedger) LoadLedger(data []byte) error {
	decoded, limits, stats, err := decodeLedger(data)
	if err != nil {
		l.mu.Lock()
		l.stats.Rejected++
		l.mu.Unlock()
		return err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.planes = decoded
	l.limits = limits
	l.stats = stats
	return nil
}

func decodeLedger(data []byte) (map[string]*planeRow, LedgerConfig, LedgerStats, error) {
	if len(data) < ledgerFrame {
		return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
	}
	body := data[8 : len(data)-4]
	checksum := binary.LittleEndian.Uint32(data[len(data)-4:])
	if crc32.ChecksumIEEE(body) != checksum {
		return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
	}

	d := &ledgerDecoder{data: data[:len(data)-4]}
	magic, err := d.u64()
	if err != nil || magic != binary.LittleEndian.Uint64(ledgerMagic[:]) {
		return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
	}
	version, err := d.u32()
	if err != nil || version != ledgerVersion {
		return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
	}

	rawLimits := make([]uint32, 4)
	for i := range rawLimits {
		v, err := d.u32()
		if err != nil {
			return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
		}
		rawLimits[i] = v
	}
	limits := LedgerConfig{
		MaxPlanes:        int(rawLimits[0]),
		MaxClaimsPerPass: int(rawLimits[1]),
		MaxSpansPerPlane: int(rawLimits[2]),
		MaxScanPerSeal:   int(rawLimits[3]),
	}
	if limits.MaxPlanes <= 0 || limits.MaxClaimsPerPass <= 0 ||
		limits.MaxSpansPerPlane <= 0 || limits.MaxScanPerSeal <= 0 {
		return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
	}

	stats, err := decodeStats(d)
	if err != nil {
		return nil, LedgerConfig{}, LedgerStats{}, err
	}

	planeCount, err := d.u32()
	if err != nil || int(planeCount) > limits.MaxPlanes {
		return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
	}

	planes := make(map[string]*planeRow, planeCount)
	var liveSpans int
	var liveTiles int64
	for pi := uint32(0); pi < planeCount; pi++ {
		plane, err := decodePlane(d, limits)
		if err != nil {
			return nil, LedgerConfig{}, LedgerStats{}, err
		}
		if plane.id == "" {
			return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
		}
		if _, dup := planes[plane.id]; dup {
			return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
		}
		planes[plane.id] = plane
		liveSpans += len(plane.spans)
		liveTiles += plane.tiles
	}
	if len(d.data) != 0 {
		return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
	}
	if stats.Planes != len(planes) || stats.Spans != liveSpans || stats.Tiles != liveTiles {
		return nil, LedgerConfig{}, LedgerStats{}, ErrBadLedger
	}
	return planes, limits, stats, nil
}

func decodeStats(d *ledgerDecoder) (LedgerStats, error) {
	fields := make([]uint64, 11)
	for i := range fields {
		v, err := d.u64()
		if err != nil {
			return LedgerStats{}, ErrBadLedger
		}
		fields[i] = v
	}
	return LedgerStats{
		Planes:    int(fields[0]),
		Opens:     int64(fields[1]),
		Seals:     int64(fields[2]),
		Claims:    int64(fields[3]),
		Abandons:  int64(fields[4]),
		Evictions: int64(fields[5]),
		Rejected:  int64(fields[6]),
		Stale:     int64(fields[7]),
		Spans:     int(fields[8]),
		Tiles:     int64(fields[9]),
		Scanned:   int64(fields[10]),
	}, nil
}

func decodePlane(d *ledgerDecoder, limits LedgerConfig) (*planeRow, error) {
	id, err := d.str()
	if err != nil {
		return nil, ErrBadLedger
	}
	cols, err := d.u32()
	if err != nil {
		return nil, ErrBadLedger
	}
	rows, err := d.u32()
	if err != nil {
		return nil, ErrBadLedger
	}
	openPass, err := d.u64()
	if err != nil {
		return nil, ErrBadLedger
	}
	nextPass, err := d.u64()
	if err != nil {
		return nil, ErrBadLedger
	}
	sealed, err := d.u64()
	if err != nil {
		return nil, ErrBadLedger
	}
	watermark, err := d.u64()
	if err != nil {
		return nil, ErrBadLedger
	}
	tiles, err := d.u64()
	if err != nil {
		return nil, ErrBadLedger
	}
	if cols == 0 || rows == 0 {
		return nil, ErrBadLedger
	}
	if openPass != 0 && openPass != nextPass {
		return nil, ErrBadLedger
	}
	if nextPass < openPass || sealed > nextPass || watermark > sealed {
		return nil, ErrBadLedger
	}

	plane := &planeRow{
		id:        id,
		cols:      int(cols),
		rows:      int(rows),
		openPass:  openPass,
		nextPass:  nextPass,
		sealed:    sealed,
		watermark: watermark,
		tiles:     int64(tiles),
		claimed:   make(map[int]struct{}),
	}

	claimCount, err := d.u32()
	if err != nil || int(claimCount) > limits.MaxClaimsPerPass {
		return nil, ErrBadLedger
	}
	if openPass == 0 && claimCount != 0 {
		return nil, ErrBadLedger
	}
	plane.claims = make([]ClaimView, 0, claimCount)
	keys := make(map[int]struct{}, claimCount)
	for i := uint32(0); i < claimCount; i++ {
		col, err := d.u32()
		if err != nil {
			return nil, ErrBadLedger
		}
		row, err := d.u32()
		if err != nil {
			return nil, ErrBadLedger
		}
		if col >= uint32(plane.cols) || row >= uint32(plane.rows) {
			return nil, ErrBadLedger
		}
		key := int(row)*plane.cols + int(col)
		if _, dup := keys[key]; dup {
			return nil, ErrBadLedger
		}
		keys[key] = struct{}{}
		plane.claims = append(plane.claims, ClaimView{
			PlaneID: id,
			Pass:    openPass,
			Col:     int(col),
			Row:     int(row),
			Seq:     int(i),
		})
	}
	plane.claimed = keys

	spanCount, err := d.u32()
	if err != nil || int(spanCount) > limits.MaxSpansPerPlane {
		return nil, ErrBadLedger
	}
	plane.spans = make([]SpanView, 0, spanCount)
	var spanTiles int64
	seen := make(map[[2]int]struct{}, spanCount)
	for i := uint32(0); i < spanCount; i++ {
		pass, err := d.u64()
		if err != nil {
			return nil, ErrBadLedger
		}
		row, err := d.u32()
		if err != nil {
			return nil, ErrBadLedger
		}
		startCol, err := d.u32()
		if err != nil {
			return nil, ErrBadLedger
		}
		endCol, err := d.u32()
		if err != nil {
			return nil, ErrBadLedger
		}
		spanTileCount, err := d.u32()
		if err != nil {
			return nil, ErrBadLedger
		}
		if pass == 0 || pass > sealed || pass <= watermark {
			return nil, ErrBadLedger
		}
		if row >= uint32(plane.rows) || startCol >= uint32(plane.cols) ||
			endCol >= uint32(plane.cols) || endCol < startCol {
			return nil, ErrBadLedger
		}
		if int(spanTileCount) != int(endCol-startCol)+1 {
			return nil, ErrBadLedger
		}
		key := [2]int{int(row), int(startCol)}
		if _, dup := seen[key]; dup {
			return nil, ErrBadLedger
		}
		seen[key] = struct{}{}
		spanTiles += int64(spanTileCount)
		plane.spans = append(plane.spans, SpanView{
			PlaneID:  id,
			Pass:     pass,
			Row:      int(row),
			StartCol: int(startCol),
			EndCol:   int(endCol),
			Tiles:    int(spanTileCount),
		})
	}
	if spanTiles != plane.tiles {
		return nil, ErrBadLedger
	}
	return plane, nil
}

package task

import (
	"crypto/sha256"
	"encoding/binary"
	"sort"
)

const (
	ledgerMagic       = "LCRING01"
	ledgerVersion     = uint32(1)
	ledgerHeaderBytes = len(ledgerMagic) + 4 + 8 + sha256.Size
)

// PurgeStale removes candidate tickets whose cut is older than the current cut
// and reports how many were dropped. It is a no-op before the first cut.
func (r *LightCandidateRing) PurgeStale() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.cut == 0 {
		return 0
	}

	purged := 0
	for clusterID, bucket := range r.rings {
		hasStale := false
		for i := 0; i < bucket.size; i++ {
			if bucket.at(i).Cut < r.cut {
				hasStale = true
				break
			}
		}
		if !hasStale {
			continue
		}
		kept := make([]CandidateView, 0, bucket.size)
		for i := 0; i < bucket.size; i++ {
			candidate := bucket.at(i)
			if candidate.Cut < r.cut {
				r.removeTicketFromLight(candidate)
				purged++
				continue
			}
			kept = append(kept, candidate)
		}
		if len(kept) == 0 {
			delete(r.rings, clusterID)
			continue
		}
		r.rings[clusterID] = newCandidateBucket(bucket.cut, kept)
	}

	if purged != 0 {
		r.stats.Outstanding -= purged
		r.stats.Purged += int64(purged)
	}
	return purged
}

// Stats reports the counters of the ring.
func (r *LightCandidateRing) Stats() RingStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// Scans reports how many candidate records the last drain inspected.
func (r *LightCandidateRing) Scans() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastScanned
}

// ExportRing exports the lights, cluster rings, cut, ticket sequence and
// counters as an opaque byte string. The encoding is not part of the API
// contract.
func (r *LightCandidateRing) ExportRing() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !validRingConfig(r.cfg) {
		return nil, ErrBadLedger
	}

	writer := ledgerWriter{data: make([]byte, 0, ledgerHeaderBytes+1024)}
	writer.intValue(r.cfg.MaxLights)
	writer.intValue(r.cfg.ClusterCount)
	writer.intValue(r.cfg.RingDepth)
	writer.intValue(r.cfg.MaxScanPerDrain)
	writer.uintValue(r.cut)
	writer.uintValue(r.seq)
	writer.int64Value(r.lastScanned)
	writer.stats(r.stats)

	lightIDs := make([]string, 0, len(r.lights))
	for id := range r.lights {
		lightIDs = append(lightIDs, id)
	}
	sort.Strings(lightIDs)
	writer.uintValue(uint64(len(lightIDs)))
	for _, id := range lightIDs {
		entry := r.lights[id]
		writer.stringValue(id)
		writer.intValue(entry.view.Radius)
		writer.intValue(entry.view.Priority)
		writer.intValue(entry.view.Tickets)
		writer.int64Value(entry.view.Publishes)
	}

	clusterIDs := make([]int, 0, len(r.rings))
	for clusterID := range r.rings {
		clusterIDs = append(clusterIDs, clusterID)
	}
	sort.Ints(clusterIDs)
	writer.uintValue(uint64(len(clusterIDs)))
	for _, clusterID := range clusterIDs {
		bucket := r.rings[clusterID]
		writer.intValue(clusterID)
		writer.uintValue(bucket.cut)
		writer.uintValue(uint64(bucket.size))
		for i := 0; i < bucket.size; i++ {
			candidate := bucket.at(i)
			writer.intValue(candidate.ClusterID)
			writer.stringValue(candidate.LightID)
			writer.uintValue(candidate.Cut)
			writer.uintValue(candidate.Ticket)
			writer.intValue(candidate.Priority)
		}
	}

	payload := writer.data
	checksum := sha256.Sum256(payload)
	encoded := make([]byte, ledgerHeaderBytes+len(payload))
	copy(encoded, ledgerMagic)
	binary.LittleEndian.PutUint32(encoded[len(ledgerMagic):], ledgerVersion)
	binary.LittleEndian.PutUint64(encoded[len(ledgerMagic)+4:], uint64(len(payload)))
	copy(encoded[len(ledgerMagic)+12:], checksum[:])
	copy(encoded[ledgerHeaderBytes:], payload)
	return encoded, nil
}

// LoadRing replaces the whole ring state with an exported byte string after
// validating the complete payload. A malformed payload leaves the ring
// untouched.
func (r *LightCandidateRing) LoadRing(data []byte) error {
	loaded, ok := decodeRingLedger(data)
	if !ok {
		return ErrBadLedger
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = loaded.cfg
	r.cut = loaded.cut
	r.seq = loaded.seq
	r.lights = loaded.lights
	r.rings = loaded.rings
	r.stats = loaded.stats
	r.lastScanned = loaded.lastScanned
	return nil
}

type ledgerWriter struct {
	data []byte
}

func (w *ledgerWriter) uintValue(value uint64) {
	var encoded [8]byte
	binary.LittleEndian.PutUint64(encoded[:], value)
	w.data = append(w.data, encoded[:]...)
}

func (w *ledgerWriter) intValue(value int) {
	w.uintValue(uint64(int64(value)))
}

func (w *ledgerWriter) int64Value(value int64) {
	w.uintValue(uint64(value))
}

func (w *ledgerWriter) stringValue(value string) {
	w.uintValue(uint64(len(value)))
	w.data = append(w.data, value...)
}

func (w *ledgerWriter) stats(stats RingStats) {
	w.intValue(stats.Lights)
	w.intValue(stats.Enrolls)
	w.intValue(stats.Retires)
	w.int64Value(stats.Cuts)
	w.int64Value(stats.Publishes)
	w.int64Value(stats.Drains)
	w.int64Value(stats.Purged)
	w.int64Value(stats.Dropped)
	w.int64Value(stats.Rejected)
	w.int64Value(stats.Stale)
	w.int64Value(stats.Issued)
	w.intValue(stats.Outstanding)
	w.int64Value(stats.Scanned)
}

type ledgerReader struct {
	data []byte
	off  int
	bad  bool
}

func (r *ledgerReader) uintValue() uint64 {
	if r.bad || r.off+8 > len(r.data) {
		r.bad = true
		return 0
	}
	value := binary.LittleEndian.Uint64(r.data[r.off : r.off+8])
	r.off += 8
	return value
}

func (r *ledgerReader) intValue() int {
	value := r.uintValue()
	if r.bad || value > uint64(maxIntValue()) {
		r.bad = true
		return 0
	}
	return int(value)
}

func (r *ledgerReader) int64Value() int64 {
	value := r.uintValue()
	if r.bad || value > uint64(maxInt64Value()) {
		r.bad = true
		return 0
	}
	return int64(value)
}

func (r *ledgerReader) stringValue() string {
	length := r.uintValue()
	if r.bad || length > uint64(len(r.data)-r.off) {
		r.bad = true
		return ""
	}
	value := string(r.data[r.off : r.off+int(length)])
	r.off += int(length)
	return value
}

func (r *ledgerReader) stats() RingStats {
	return RingStats{
		Lights:      r.intValue(),
		Enrolls:     r.intValue(),
		Retires:     r.intValue(),
		Cuts:        r.int64Value(),
		Publishes:   r.int64Value(),
		Drains:      r.int64Value(),
		Purged:      r.int64Value(),
		Dropped:     r.int64Value(),
		Rejected:    r.int64Value(),
		Stale:       r.int64Value(),
		Issued:      r.int64Value(),
		Outstanding: r.intValue(),
		Scanned:     r.int64Value(),
	}
}

type loadedRing struct {
	cfg         RingConfig
	cut         uint64
	seq         uint64
	lastScanned int64
	lights      map[string]*lightEntry
	rings       map[int]*candidateBucket
	stats       RingStats
}

func decodeRingLedger(data []byte) (loadedRing, bool) {
	var loaded loadedRing
	if len(data) < ledgerHeaderBytes || string(data[:len(ledgerMagic)]) != ledgerMagic {
		return loaded, false
	}
	if binary.LittleEndian.Uint32(data[len(ledgerMagic):]) != ledgerVersion {
		return loaded, false
	}
	payloadLength := binary.LittleEndian.Uint64(data[len(ledgerMagic)+4:])
	if payloadLength != uint64(len(data)-ledgerHeaderBytes) {
		return loaded, false
	}
	payload := data[ledgerHeaderBytes:]
	checksum := sha256.Sum256(payload)
	if string(checksum[:]) != string(data[len(ledgerMagic)+12:ledgerHeaderBytes]) {
		return loaded, false
	}

	reader := ledgerReader{data: payload}
	loaded.cfg = RingConfig{
		MaxLights:       reader.intValue(),
		ClusterCount:    reader.intValue(),
		RingDepth:       reader.intValue(),
		MaxScanPerDrain: reader.intValue(),
	}
	loaded.cut = reader.uintValue()
	loaded.seq = reader.uintValue()
	loaded.lastScanned = reader.int64Value()
	loaded.stats = reader.stats()
	if reader.bad || !validRingConfig(loaded.cfg) || loaded.cut > uint64(maxInt64Value()) || loaded.seq > uint64(maxInt64Value()) ||
		loaded.stats.Outstanding > (len(reader.data)-reader.off)/40 {
		return loaded, false
	}

	lightCount := reader.uintValue()
	if reader.bad || lightCount > uint64(len(reader.data)-reader.off)/32 {
		return loaded, false
	}
	loaded.lights = make(map[string]*lightEntry, int(lightCount))
	expectedTickets := make(map[string]int, int(lightCount))
	for i := uint64(0); i < lightCount; i++ {
		id := reader.stringValue()
		radius := reader.intValue()
		priority := reader.intValue()
		tickets := reader.intValue()
		publishes := reader.int64Value()
		if reader.bad || id == "" || radius <= 0 || priority < 0 || tickets < 0 ||
			publishes < int64(tickets) || publishes > int64(loaded.seq) {
			return loaded, false
		}
		if _, exists := loaded.lights[id]; exists {
			return loaded, false
		}
		entry := &lightEntry{view: LightView{
			LightID:   id,
			Radius:    radius,
			Priority:  priority,
			Publishes: publishes,
		}}
		loaded.lights[id] = entry
		expectedTickets[id] = tickets
	}

	ringCount := reader.uintValue()
	if reader.bad || ringCount > uint64(len(reader.data)-reader.off)/24 {
		return loaded, false
	}
	loaded.rings = make(map[int]*candidateBucket, int(ringCount))
	seenTickets := make(map[uint64]struct{}, loaded.stats.Outstanding)
	for i := uint64(0); i < ringCount; i++ {
		clusterID := reader.intValue()
		bucketCut := reader.uintValue()
		itemCount := reader.uintValue()
		if reader.bad || clusterID < 0 || clusterID >= loaded.cfg.ClusterCount || bucketCut != loaded.cut {
			return loaded, false
		}
		if _, exists := loaded.rings[clusterID]; exists || itemCount > uint64(loaded.cfg.RingDepth) {
			return loaded, false
		}
		if itemCount > uint64(len(reader.data)-reader.off)/40 {
			return loaded, false
		}
		items := make([]CandidateView, 0, int(itemCount))
		for j := uint64(0); j < itemCount; j++ {
			candidate := CandidateView{
				ClusterID: reader.intValue(),
				LightID:   reader.stringValue(),
				Cut:       reader.uintValue(),
				Ticket:    reader.uintValue(),
				Priority:  reader.intValue(),
			}
			if reader.bad || candidate.ClusterID != clusterID || candidate.Cut != loaded.cut ||
				candidate.Ticket == 0 || candidate.Ticket > loaded.seq || candidate.Priority < 0 {
				return loaded, false
			}
			entry, ok := loaded.lights[candidate.LightID]
			if !ok || entry.hasTicket(clusterID) {
				return loaded, false
			}
			if _, exists := seenTickets[candidate.Ticket]; exists {
				return loaded, false
			}
			seenTickets[candidate.Ticket] = struct{}{}
			entry.addTicket(clusterID, candidate.Ticket)
			items = append(items, candidate)
		}
		loaded.rings[clusterID] = newCandidateBucket(bucketCut, items)
	}
	if reader.bad || reader.off != len(reader.data) {
		return loaded, false
	}

	if loaded.stats.Lights != len(loaded.lights) ||
		loaded.stats.Enrolls < loaded.stats.Lights ||
		loaded.stats.Retires != loaded.stats.Enrolls-loaded.stats.Lights ||
		loaded.stats.Outstanding != len(seenTickets) ||
		loaded.stats.Publishes != int64(loaded.seq) ||
		loaded.stats.Issued != int64(loaded.seq) ||
		loaded.stats.Cuts != int64(loaded.cut) ||
		loaded.stats.Drains < 0 ||
		loaded.stats.Purged < 0 ||
		loaded.stats.Dropped < 0 ||
		loaded.stats.Rejected < 0 ||
		loaded.stats.Stale < 0 ||
		loaded.stats.Scanned < 0 ||
		loaded.lastScanned < 0 {
		return loaded, false
	}
	for id, entry := range loaded.lights {
		if entry.outstanding != expectedTickets[id] || entry.view.Tickets != entry.outstanding {
			return loaded, false
		}
	}
	return loaded, true
}

func maxIntValue() int {
	return int(^uint(0) >> 1)
}

func maxInt64Value() int64 {
	return int64(^uint64(0) >> 1)
}

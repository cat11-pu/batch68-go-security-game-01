package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/gob"
	"io"
	"math"
	"sort"
)

// ledgerMagic marks an exported gamut band ledger payload.
var ledgerMagic = []byte("gamut-band-ledger-v1")

// ledgerSnapshot is the on-the-wire shape of one full ledger. Its encoding is
// opaque to callers; the checksum prefix makes any truncation or tampering
// fail the full validation before any state is replaced.
type ledgerSnapshot struct {
	Config BandConfig
	Stats  RemapStats
	Spaces []spaceSnapshot
}

type spaceSnapshot struct {
	View  SpaceView
	Bands []BandView
}

// PixelsUsed reports how many pixels the current sealed revision of one color
// space has already remapped.
func (g *GamutBandRemap) PixelsUsed(id string) (int64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return 0, false
	}
	return entry.view.Pixels, true
}

// RemapFrame remaps one frame of pixels through the sealed band table. The
// space must be sealed, the revision must be the current revision, pixels must
// be positive, the band table must fit the remap scan budget and the frame must
// fit the remaining revision pixel budget. A rejected frame consumes no budget.
func (g *GamutBandRemap) RemapFrame(id string, revision uint64, pixels int) (RemapView, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	entry, ok := g.spaces[id]
	if !ok {
		return RemapView{}, g.reject(ErrSpaceMissing)
	}
	if !entry.view.Sealed {
		return RemapView{}, g.reject(ErrNotSealed)
	}
	if revision != entry.view.Revision {
		g.stats.Stale++
		return RemapView{}, g.reject(ErrStaleRevision)
	}
	if pixels <= 0 {
		return RemapView{}, g.reject(ErrInvalidArgument)
	}
	scanned := len(entry.bands)
	if scanned > g.cfg.MaxScanPerRemap {
		return RemapView{}, g.reject(ErrScanBudget)
	}
	remaining := g.cfg.MaxPixelsPerRev - entry.view.Pixels
	if int64(pixels) > remaining {
		return RemapView{}, g.reject(ErrPixelBudget)
	}
	entry.view.Pixels += int64(pixels)
	g.stats.Remaps++
	g.stats.Pixels += int64(pixels)
	g.stats.Scanned = int64(scanned)
	return RemapView{
		SpaceID:  entry.view.SpaceID,
		Output:   entry.view.Output,
		Revision: entry.view.Revision,
		Pixels:   pixels,
		Bands:    scanned,
		Scanned:  scanned,
	}, nil
}

// Stats reports the counters of the ledger.
func (g *GamutBandRemap) Stats() RemapStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// ExportBandTable exports the color spaces, band tables, revisions and counters as
// an opaque byte string. The encoding is not part of the API contract.
func (g *GamutBandRemap) ExportBandTable() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snap := ledgerSnapshot{Config: g.cfg, Stats: g.stats}
	ids := make([]string, 0, len(g.spaces))
	for id := range g.spaces {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		entry := g.spaces[id]
		bands := make([]BandView, len(entry.bands))
		for i, band := range entry.bands {
			bands[i] = entry.projectBand(band)
		}
		snap.Spaces = append(snap.Spaces, spaceSnapshot{
			View:  entry.publicView(),
			Bands: bands,
		})
	}

	var body bytes.Buffer
	if err := gob.NewEncoder(&body).Encode(&snap); err != nil {
		return nil, err
	}
	digest := sha256.Sum256(body.Bytes())
	payload := make([]byte, 0, len(ledgerMagic)+len(digest)+body.Len())
	payload = append(payload, ledgerMagic...)
	payload = append(payload, digest[:]...)
	payload = append(payload, body.Bytes()...)
	return payload, nil
}

// LoadBandTable replaces the whole ledger state with an exported byte string after
// validating the complete payload. A malformed payload leaves the ledger
// untouched.
func (g *GamutBandRemap) LoadBandTable(data []byte) error {
	snap, err := decodeLedger(data)
	if err != nil {
		g.mu.Lock()
		g.stats.Rejected++
		g.mu.Unlock()
		return err
	}
	if err := validateSnapshot(snap); err != nil {
		g.mu.Lock()
		g.stats.Rejected++
		g.mu.Unlock()
		return err
	}

	entries := make(map[string]*spaceEntry, len(snap.Spaces))
	var bandCount int
	for _, space := range snap.Spaces {
		entry := &spaceEntry{
			view:  space.View,
			bands: append([]BandView(nil), space.Bands...),
		}
		entries[space.View.SpaceID] = entry
		bandCount += len(space.Bands)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.spaces = entries
	g.stats = snap.Stats
	g.stats.Spaces = len(entries)
	g.stats.Bands = bandCount
	return nil
}

func decodeLedger(data []byte) (ledgerSnapshot, error) {
	var snap ledgerSnapshot
	digestLen := sha256.Size
	if len(data) < len(ledgerMagic)+digestLen {
		return snap, ErrBadLedger
	}
	if !bytes.Equal(data[:len(ledgerMagic)], ledgerMagic) {
		return snap, ErrBadLedger
	}
	digest := data[len(ledgerMagic) : len(ledgerMagic)+digestLen]
	body := data[len(ledgerMagic)+digestLen:]
	sum := sha256.Sum256(body)
	if !bytes.Equal(digest, sum[:]) {
		return snap, ErrBadLedger
	}
	decoder := gob.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&snap); err != nil {
		return ledgerSnapshot{}, ErrBadLedger
	}
	var extra ledgerSnapshot
	if err := decoder.Decode(&extra); err != io.EOF {
		return ledgerSnapshot{}, ErrBadLedger
	}
	return snap, nil
}

func validateSnapshot(snap ledgerSnapshot) error {
	if !validConfig(snap.Config) {
		return ErrBadLedger
	}
	stats := snap.Stats
	if stats.Registers < 0 || stats.Removes < 0 || stats.Seals < 0 || stats.Remaps < 0 ||
		stats.Rejected < 0 || stats.Stale < 0 || stats.Pixels < 0 || stats.Scanned < 0 {
		return ErrBadLedger
	}
	if len(snap.Spaces) > snap.Config.MaxSpaces {
		return ErrBadLedger
	}
	seen := make(map[string]struct{}, len(snap.Spaces))
	var totalBands int64
	for _, space := range snap.Spaces {
		view := space.View
		if view.SpaceID == "" || view.Output == "" {
			return ErrBadLedger
		}
		if _, dup := seen[view.SpaceID]; dup {
			return ErrBadLedger
		}
		seen[view.SpaceID] = struct{}{}
		if view.Bands != len(space.Bands) {
			return ErrBadLedger
		}
		if len(space.Bands) > snap.Config.MaxBands {
			return ErrBadLedger
		}
		if view.Sealed && len(space.Bands) == 0 {
			return ErrBadLedger
		}
		if !view.Sealed && view.Pixels != 0 {
			return ErrBadLedger
		}
		if view.Revision == 0 && view.Sealed {
			return ErrBadLedger
		}
		if view.Pixels < 0 || view.Pixels > snap.Config.MaxPixelsPerRev {
			return ErrBadLedger
		}
		var previousEnd int
		for i, band := range space.Bands {
			if band.SpaceID != view.SpaceID || band.Revision != view.Revision {
				return ErrBadLedger
			}
			if band.StartCode < minCodeValue || band.EndCode > maxCodeValue ||
				band.StartCode > band.EndCode ||
				band.GainPPM < minGainPPM || band.GainPPM > maxGainPPM {
				return ErrBadLedger
			}
			if i > 0 && band.StartCode <= previousEnd {
				return ErrBadLedger
			}
			previousEnd = band.EndCode
		}
		totalBands += int64(len(space.Bands))
	}
	if totalBands > math.MaxInt {
		return ErrBadLedger
	}
	return nil
}

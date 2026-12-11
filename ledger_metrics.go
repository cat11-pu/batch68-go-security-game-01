package task

import (
	"bytes"
	"container/heap"
	"crypto/sha256"
	"encoding/json"
	"sort"
)

const ledgerVersion = 1

var ledgerMagic = [4]byte{'B', 'L', 'D', '1'}

type ledgerBlob struct {
	BlobView
	RetiringAt int64 `json:"retiringAt"`
}

type ledgerLease struct {
	LeaseView
	Order  uint64 `json:"order"`
	IsRoot bool   `json:"isRoot"`
}

type ledgerData struct {
	Version    int                    `json:"version"`
	NextTicket uint64                 `json:"nextTicket"`
	NextBlob   uint64                 `json:"nextBlob"`
	NextLease  uint64                 `json:"nextLease"`
	Watermark  int64                  `json:"watermark"`
	Stats      ArenaStats             `json:"stats"`
	Tickets    map[string]TicketView  `json:"tickets"`
	Blobs      map[string]ledgerBlob  `json:"blobs"`
	Leases     map[string]ledgerLease `json:"leases"`
}

// Stats reports the counters of the arena.
func (a *BlobArena) Stats() ArenaStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// SealLedger exports an opaque byte string that carries tickets, blocks,
// leases, generations, retiring ages and counters. The encoding is not part of
// the API contract.
func (a *BlobArena) SealLedger() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	data := ledgerData{
		Version:    ledgerVersion,
		NextTicket: a.nextTicket,
		NextBlob:   a.nextBlob,
		NextLease:  a.nextLease,
		Watermark:  a.watermark,
		Stats:      a.stats,
		Tickets:    make(map[string]TicketView, len(a.tickets)),
		Blobs:      make(map[string]ledgerBlob, len(a.blobs)),
		Leases:     make(map[string]ledgerLease, len(a.leases)),
	}
	for id, entry := range a.tickets {
		data.Tickets[id] = entry.view()
	}
	for id, entry := range a.blobs {
		data.Blobs[id] = ledgerBlob{BlobView: entry.view(), RetiringAt: entry.retiringAt}
	}
	for id, entry := range a.leases {
		data.Leases[id] = ledgerLease{LeaseView: entry.view(), Order: entry.order, IsRoot: entry.isRoot}
	}
	body, err := json.Marshal(data)
	if err != nil {
		return nil, ErrBadLedger
	}
	sum := sha256.Sum256(body)
	out := make([]byte, 0, len(ledgerMagic)+len(sum)+len(body))
	out = append(out, ledgerMagic[:]...)
	out = append(out, sum[:]...)
	out = append(out, body...)
	return out, nil
}

// OpenLedger replaces the arena state with a sealed ledger after validating the
// complete payload. A malformed payload leaves the arena untouched.
func (a *BlobArena) OpenLedger(data []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	restored, err := decodeLedger(data, a.cfg)
	if err != nil {
		return ErrBadLedger
	}
	a.nextTicket = restored.nextTicket
	a.nextBlob = restored.nextBlob
	a.nextLease = restored.nextLease
	a.watermark = restored.watermark
	a.tickets = restored.tickets
	a.openKeys = restored.openKeys
	a.blobs = restored.blobs
	a.blobByDigest = restored.blobByDigest
	a.retiring = restored.retiring
	a.retireQueue = restored.retireQueue
	a.leases = restored.leases
	a.stats = restored.stats
	return nil
}

func decodeLedger(data []byte, cfg BlobLimits) (*BlobArena, error) {
	headerLen := len(ledgerMagic) + sha256.Size
	if len(data) <= headerLen || !bytes.Equal(data[:len(ledgerMagic)], ledgerMagic[:]) {
		return nil, ErrBadLedger
	}
	sum := data[len(ledgerMagic):headerLen]
	body := data[headerLen:]
	want := sha256.Sum256(body)
	if !bytes.Equal(sum, want[:]) {
		return nil, ErrBadLedger
	}

	var wire ledgerData
	if err := json.Unmarshal(body, &wire); err != nil || wire.Version != ledgerVersion ||
		wire.NextTicket == 0 || wire.NextBlob == 0 || wire.NextLease == 0 {
		return nil, ErrBadLedger
	}

	restored := NewBlobArena(cfg)
	restored.nextTicket = wire.NextTicket
	restored.nextBlob = wire.NextBlob
	restored.nextLease = wire.NextLease
	restored.watermark = wire.Watermark
	restored.stats = wire.Stats

	maxTicket := uint64(0)
	for id, view := range wire.Tickets {
		state, ok := parseTicketState(view.State)
		if !ok || view.TicketID != id || view.TicketID != ticketID(view.Generation) ||
			view.Namespace == "" || view.Key == "" || view.Digest == "" || view.Bytes < 0 || view.Generation == 0 {
			return nil, ErrBadLedger
		}
		restored.tickets[id] = &ticketEntry{
			namespace: view.Namespace, key: view.Key, digest: view.Digest,
			bytes: view.Bytes, generation: view.Generation, state: state,
		}
		if view.Generation > maxTicket {
			maxTicket = view.Generation
		}
		switch state {
		case ticketStateOpen:
			key := namespaceKey{namespace: view.Namespace, key: view.Key}
			if _, exists := restored.openKeys[key]; exists {
				return nil, ErrBadLedger
			}
			restored.openKeys[key] = id
		case ticketStateCommitted, ticketStateAborted:
		default:
			return nil, ErrBadLedger
		}
	}
	if maxTicket >= wire.NextTicket {
		return nil, ErrBadLedger
	}

	maxBlob := uint64(0)
	expectedRoots := make(map[string]int, len(wire.Blobs))
	for id, item := range wire.Blobs {
		view := item.BlobView
		state, ok := parseBlobState(view.State)
		if !ok || view.BlobID != id || view.BlobID != blobID(view.Generation) ||
			view.Digest == "" || view.Bytes < 0 || view.Generation == 0 || view.Leases < 0 {
			return nil, ErrBadLedger
		}
		if _, exists := restored.blobByDigest[view.Digest]; exists {
			return nil, ErrBadLedger
		}
		blob := &blobEntry{
			digest: view.Digest, bytes: view.Bytes, generation: view.Generation,
			state: state, retiringAt: item.RetiringAt,
		}
		restored.blobs[id] = blob
		restored.blobByDigest[view.Digest] = id
		expectedRoots[id] = view.Leases
		if view.Generation > maxBlob {
			maxBlob = view.Generation
		}
		switch state {
		case blobStateSealed:
		case blobStateRetiring:
			restored.retiring[id] = blob
			heap.Push(&restored.retireQueue, blob)
		case blobStateSwept:
		default:
			return nil, ErrBadLedger
		}
	}
	if maxBlob >= wire.NextBlob {
		return nil, ErrBadLedger
	}

	active := make([]*leaseEntry, 0)
	maxLease := uint64(0)
	for id, item := range wire.Leases {
		view := item.LeaseView
		state, ok := parseLeaseState(view.State)
		blob := restored.blobs[view.BlobID]
		if !ok || item.Order == 0 || view.LeaseID != id || view.LeaseID != leaseID(item.Order) ||
			view.BlobID == "" || blob == nil || view.Generation != blob.generation {
			return nil, ErrBadLedger
		}
		if item.IsRoot && view.ExpiresAt != 0 {
			return nil, ErrBadLedger
		}
		lease := &leaseEntry{
			blob: blob, owner: view.Owner, expiresAt: view.ExpiresAt,
			state: state, order: item.Order, isRoot: item.IsRoot,
		}
		restored.leases[id] = lease
		if item.Order > maxLease {
			maxLease = item.Order
		}
		switch state {
		case leaseStateActive:
			active = append(active, lease)
		case leaseStateExpired, leaseStateReleased:
		default:
			return nil, ErrBadLedger
		}
	}
	if maxLease >= wire.NextLease {
		return nil, ErrBadLedger
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].order == active[j].order {
			return active[i].blob.id() < active[j].blob.id()
		}
		return active[i].order < active[j].order
	})
	for _, lease := range active {
		blob := lease.blob
		lease.linked = true
		if blob.tail == nil {
			blob.head = lease
			blob.tail = lease
		} else {
			lease.prev = blob.tail
			blob.tail.next = lease
			blob.tail = lease
		}
		blob.active++
		if lease.isRoot {
			blob.roots++
		}
	}
	for id, blob := range restored.blobs {
		if blob.roots != expectedRoots[id] {
			return nil, ErrBadLedger
		}
	}

	if err := restored.Validate(); err != nil {
		return nil, ErrBadLedger
	}
	return restored, nil
}

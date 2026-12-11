package task

import (
	"errors"
	"strconv"
	"sync"
)

// Errors reported by the blob arena.
var (
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrKeyBusy            = errors.New("namespace key already has an open ticket")
	ErrDigestSizeConflict = errors.New("digest already sealed with another size")
	ErrBlobTooLarge       = errors.New("blob exceeds the size limit")
	ErrStagingCap         = errors.New("open staging ticket capacity exhausted")
	ErrBlobCap            = errors.New("sealed blob capacity exhausted")
	ErrLeaseCap           = errors.New("lease capacity exhausted")
	ErrTicketNotFound     = errors.New("staging ticket not found")
	ErrTicketClosed       = errors.New("staging ticket already settled")
	ErrBlobNotFound       = errors.New("blob not found")
	ErrBlobNotSealed      = errors.New("blob is not sealed")
	ErrLeaseNotFound      = errors.New("lease not found")
	ErrLeaseExpired       = errors.New("lease has expired")
	ErrLeaseClosed        = errors.New("lease already released")
	ErrStateConflict      = errors.New("blob state does not allow the operation")
	ErrBadLedger          = errors.New("malformed ledger payload")
)

// Ticket states kept by the arena.
const (
	TicketOpen      = "open"
	TicketCommitted = "committed"
	TicketAborted   = "aborted"
)

// Blob states kept by the arena.
const (
	BlobSealed   = "sealed"
	BlobRetiring = "retiring"
	BlobSwept    = "swept"
)

// Lease states kept by the arena.
const (
	LeaseActive   = "active"
	LeaseExpired  = "expired"
	LeaseReleased = "released"
)

// BlobLimits bounds one arena. MaxStaged counts only open tickets, Grace is the
// minimum age a retiring blob must reach before a sweep may take it.
type BlobLimits struct {
	MaxBlobs         int
	MaxStaged        int
	MaxLeasesPerBlob int
	MaxBlobBytes     int64
	Grace            int64
}

// TicketView is the externally visible state of one staged namespace key.
type TicketView struct {
	TicketID   string
	Namespace  string
	Key        string
	Digest     string
	Bytes      int64
	State      string
	Generation uint64
}

// BlobView is the externally visible state of one sealed content block.
type BlobView struct {
	BlobID     string
	Digest     string
	Bytes      int64
	State      string
	Generation uint64
	Leases     int
}

// LeaseView is the externally visible state of one lease token.
type LeaseView struct {
	LeaseID    string
	BlobID     string
	Owner      string
	State      string
	ExpiresAt  int64
	Generation uint64
}

type ticketState uint8

const (
	ticketStateOpen ticketState = iota + 1
	ticketStateCommitted
	ticketStateAborted
)

type blobState uint8

const (
	blobStateSealed blobState = iota + 1
	blobStateRetiring
	blobStateSwept
)

type leaseState uint8

const (
	leaseStateActive leaseState = iota + 1
	leaseStateExpired
	leaseStateReleased
)

// ArenaStats counts the activity of one arena.
type ArenaStats struct {
	Blobs    int
	Sealed   int
	Retiring int
	Swept    int
	Staged   int
	Leases   int

	Commits   int64
	DedupHits int64
	Renewals  int64
	Releases  int64
	Sweeps    int64
	Rejected  int64

	LiveBytes int64
}

// BlobArena stages namespace keys against content digests, seals them into
// blocks and keeps blocks alive through lease tokens rather than raw refcounts.
type BlobArena struct {
	cfg BlobLimits
	mu  sync.Mutex

	nextTicket uint64
	nextBlob   uint64
	nextLease  uint64
	watermark  int64

	tickets      map[string]*ticketEntry
	openKeys     map[namespaceKey]string
	blobs        map[string]*blobEntry
	blobByDigest map[string]string
	retiring     map[string]*blobEntry
	retireQueue  retireQueue
	leases       map[string]*leaseEntry
	stats        ArenaStats
}

type retireQueue []*blobEntry

func (q retireQueue) Len() int { return len(q) }

func (q retireQueue) Less(i, j int) bool {
	if q[i].retiringAt == q[j].retiringAt {
		return q[i].generation < q[j].generation
	}
	return q[i].retiringAt < q[j].retiringAt
}

func (q retireQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }

func (q *retireQueue) Push(value any) {
	*q = append(*q, value.(*blobEntry))
}

func (q *retireQueue) Pop() any {
	old := *q
	last := old[len(old)-1]
	old[len(old)-1] = nil
	*q = old[:len(old)-1]
	if len(*q) == 0 {
		*q = nil
	}
	return last
}

// namespaceKey identifies the namespace object a staging ticket owns.
type namespaceKey struct {
	namespace string
	key       string
}

// ticketEntry is one staging ticket and the bookkeeping that is not part of its
// public view.
type ticketEntry struct {
	namespace  string
	key        string
	digest     string
	bytes      int64
	generation uint64
	state      ticketState
}

// blobEntry is one sealed block and the bookkeeping that is not part of its
// public view.
type blobEntry struct {
	digest     string
	bytes      int64
	generation uint64
	state      blobState
	retiringAt int64
	roots      int
	active     int
	head       *leaseEntry
	tail       *leaseEntry
}

// leaseEntry is one lease token and the bookkeeping that is not part of its
// public view.
type leaseEntry struct {
	blob      *blobEntry
	owner     string
	prev      *leaseEntry
	next      *leaseEntry
	order     uint64
	expiresAt int64
	state     leaseState
	isRoot    bool
	linked    bool
}

// NewBlobArena builds an empty arena with the given bounds.
func NewBlobArena(limits BlobLimits) *BlobArena {
	return &BlobArena{
		cfg:          limits,
		nextTicket:   1,
		nextBlob:     1,
		nextLease:    1,
		tickets:      make(map[string]*ticketEntry),
		openKeys:     make(map[namespaceKey]string),
		blobs:        make(map[string]*blobEntry),
		blobByDigest: make(map[string]string),
		retiring:     make(map[string]*blobEntry),
		leases:       make(map[string]*leaseEntry),
	}
}

func (s ticketState) name() string {
	switch s {
	case ticketStateOpen:
		return TicketOpen
	case ticketStateCommitted:
		return TicketCommitted
	case ticketStateAborted:
		return TicketAborted
	default:
		return ""
	}
}

func (s blobState) name() string {
	switch s {
	case blobStateSealed:
		return BlobSealed
	case blobStateRetiring:
		return BlobRetiring
	case blobStateSwept:
		return BlobSwept
	default:
		return ""
	}
}

func (s leaseState) name() string {
	switch s {
	case leaseStateActive:
		return LeaseActive
	case leaseStateExpired:
		return LeaseExpired
	case leaseStateReleased:
		return LeaseReleased
	default:
		return ""
	}
}

func parseTicketState(state string) (ticketState, bool) {
	switch state {
	case TicketOpen:
		return ticketStateOpen, true
	case TicketCommitted:
		return ticketStateCommitted, true
	case TicketAborted:
		return ticketStateAborted, true
	default:
		return 0, false
	}
}

func parseBlobState(state string) (blobState, bool) {
	switch state {
	case BlobSealed:
		return blobStateSealed, true
	case BlobRetiring:
		return blobStateRetiring, true
	case BlobSwept:
		return blobStateSwept, true
	default:
		return 0, false
	}
}

func parseLeaseState(state string) (leaseState, bool) {
	switch state {
	case LeaseActive:
		return leaseStateActive, true
	case LeaseExpired:
		return leaseStateExpired, true
	case LeaseReleased:
		return leaseStateReleased, true
	default:
		return 0, false
	}
}

func ticketID(generation uint64) string {
	return "t" + strconv.FormatUint(generation, 36)
}

func blobID(generation uint64) string {
	return "b" + strconv.FormatUint(generation, 36)
}

func leaseID(order uint64) string {
	return "l" + strconv.FormatUint(order, 36)
}

func (e *ticketEntry) view() TicketView {
	return TicketView{
		TicketID:   ticketID(e.generation),
		Namespace:  e.namespace,
		Key:        e.key,
		Digest:     e.digest,
		Bytes:      e.bytes,
		State:      e.state.name(),
		Generation: e.generation,
	}
}

func (b *blobEntry) id() string {
	return blobID(b.generation)
}

func (b *blobEntry) view() BlobView {
	return BlobView{
		BlobID:     b.id(),
		Digest:     b.digest,
		Bytes:      b.bytes,
		State:      b.state.name(),
		Generation: b.generation,
		Leases:     b.roots,
	}
}

func (l *leaseEntry) view() LeaseView {
	return LeaseView{
		LeaseID:    leaseID(l.order),
		BlobID:     l.blob.id(),
		Owner:      l.owner,
		State:      l.state.name(),
		ExpiresAt:  l.expiresAt,
		Generation: l.blob.generation,
	}
}

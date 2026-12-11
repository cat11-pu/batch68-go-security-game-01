package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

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
	cfg     BlobLimits
	mu      sync.Mutex
	seq     uint64
	tickets map[string]*ticketEntry
	blobs   map[string]*blobEntry
	leases  map[string]*leaseEntry
	stats   ArenaStats
}

// ticketEntry is one staging ticket and the bookkeeping that is not part of its
// public view.
type ticketEntry struct {
	view TicketView
}

// blobEntry is one sealed block and the bookkeeping that is not part of its
// public view.
type blobEntry struct {
	view       BlobView
	retiringAt int64
	leases     int
}

// leaseEntry is one lease token and the bookkeeping that is not part of its
// public view.
type leaseEntry struct {
	view LeaseView
}

// NewBlobArena builds an empty arena with the given bounds.
func NewBlobArena(limits BlobLimits) *BlobArena {
	return &BlobArena{
		cfg:     limits,
		seq:     1,
		tickets: make(map[string]*ticketEntry),
		blobs:   make(map[string]*blobEntry),
		leases:  make(map[string]*leaseEntry),
	}
}

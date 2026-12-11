// Package task implements an application-level inflate gate that charges
// decompressed request frames against a reserved plaintext quota.
package task

import (
	"errors"
	"sync"
)

// Errors reported by the inflate gate.
var (
	ErrInvalidArgument     = errors.New("invalid argument")
	ErrConnExists          = errors.New("connection already open")
	ErrConnUnknown         = errors.New("connection not found")
	ErrConnClosed          = errors.New("connection is closed")
	ErrConnAborted         = errors.New("connection is aborted")
	ErrConnSuspended       = errors.New("connection is suspended by the ratio gate")
	ErrConnCap             = errors.New("connection capacity exhausted")
	ErrEncodingUnsupported = errors.New("content encoding is not supported")
	ErrStaleEpoch          = errors.New("frame epoch is stale")
	ErrFrameCap            = errors.New("frame plaintext exceeds the limit")
	ErrRatioExceeded       = errors.New("compression ratio exceeded")
	ErrQuotaExhausted      = errors.New("plaintext quota exhausted")
	ErrCreditOverdraw      = errors.New("credit release exceeds the reservation")
	ErrFrameOrdinal        = errors.New("frame ordinal is unknown")
	ErrBadLedger           = errors.New("malformed ledger payload")
)

// Connection states kept by the gate.
const (
	ConnStreaming = "streaming"
	ConnSuspended = "suspended"
	ConnClosed    = "closed"
	ConnAborted   = "aborted"
)

// BudgetLimits bounds one inflate gate. RatioWarmupBytes is the wire volume a
// connection must reach before the cumulative ratio gate applies, and
// ReservationBytes is the plaintext credit reserved when a connection opens.
type BudgetLimits struct {
	MaxConnections   int
	GlobalPlainBytes int64
	MaxFramePlain    int64
	MaxRatio         int
	RatioWarmupBytes int64
	ReservationBytes int64
}

// ConnView is the externally visible state of one connection. Reserved is the
// unspent prepaid credit, Spent is the plaintext charged so far and Frames is
// the number of frames accepted under the current epoch.
type ConnView struct {
	ConnID   string
	Encoding string
	Epoch    uint64
	State    string
	Reserved int64
	Spent    int64
	Frames   int
	Wire     int64
	Plain    int64
	Ratio    float64
	Reason   string
}

// FrameReceipt is the outcome of one charged frame. TotalWire and TotalPlain
// are cumulative over the whole connection while WindowRatio is computed from
// the frames of the current epoch.
type FrameReceipt struct {
	ConnID      string
	FrameNo     int
	Epoch       uint64
	WireBytes   int64
	PlainBytes  int64
	TotalWire   int64
	TotalPlain  int64
	WindowRatio float64
	Compared    int
}

// ChargeStats counts the activity of one gate.
type ChargeStats struct {
	Open           int64
	Opened         int64
	Closed         int64
	Aborted        int64
	Renegotiated   int64
	Frames         int64
	WireBytes      int64
	PlainBytes     int64
	ReservedBytes  int64
	ReleasedBytes  int64
	RatioRejects   int64
	FrameRejects   int64
	BudgetRejects  int64
	EpochRejects   int64
	OrdinalRejects int64
	Rejected       int64
}

// InflateCreditLedger charges decompressed frames against a shared plaintext
// quota and suspends connections that break the ratio gate.
type InflateCreditLedger struct {
	limits    BudgetLimits
	mu        sync.RWMutex
	epoch     uint64
	rotated   bool
	remaining int64
	conns     map[string]*connEntry
	stats     ChargeStats
}

// connEntry is one connection and the state that is not part of its public
// view.
type connEntry struct {
	view        ConnView
	windowWire  int64
	windowPlain int64
	frames      []FrameReceipt
	totalFrames int64
	chargeMu    sync.Mutex
}

// NewInflateCreditLedger builds an empty gate with the given limits.
func NewInflateCreditLedger(limits BudgetLimits) *InflateCreditLedger {
	return &InflateCreditLedger{
		limits:    limits,
		epoch:     1,
		remaining: limits.GlobalPlainBytes,
		conns:     make(map[string]*connEntry),
	}
}

// ApplyLimits replaces the limits of the gate. Invalid limits are rejected and
// leave the previous limits in place.
func (l *InflateCreditLedger) ApplyLimits(limits BudgetLimits) error {
	if !validBudgetLimits(limits) {
		return ErrInvalidArgument
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	active := 0
	allocated := int64(0)
	for _, conn := range l.conns {
		if !activeState(conn.view.State) {
			continue
		}
		active++
		allocated += conn.view.Reserved + conn.view.Spent
	}
	if active > limits.MaxConnections || allocated > limits.GlobalPlainBytes {
		return ErrInvalidArgument
	}

	l.limits = limits
	l.remaining = limits.GlobalPlainBytes - allocated
	return nil
}

// Limits returns the limits the gate was built with.
func (l *InflateCreditLedger) Limits() BudgetLimits {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.limits
}

func activeState(state string) bool {
	return state == ConnStreaming || state == ConnSuspended
}

// validBudgetLimits reports whether the limits are usable.
func validBudgetLimits(limits BudgetLimits) bool {
	return limits.MaxConnections > 0 &&
		limits.GlobalPlainBytes > 0 &&
		limits.MaxFramePlain > 0 &&
		limits.MaxRatio > 1 &&
		limits.RatioWarmupBytes >= 0 &&
		limits.ReservationBytes > 0 &&
		limits.ReservationBytes <= limits.GlobalPlainBytes
}

// supportedEncoding reports whether one content encoding may be negotiated.
func supportedEncoding(encoding string) bool {
	switch encoding {
	case "gzip", "deflate", "zstd":
		return true
	}
	return false
}

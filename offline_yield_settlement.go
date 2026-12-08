package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while settling offline time, claiming yield and moving the
// ledger across snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrAlreadyOffline = errors.New("already offline")
	ErrNotOffline     = errors.New("not offline")
	ErrClockRollback  = errors.New("server clock rollback")
	ErrAnomaly        = errors.New("ledger anomaly")
	ErrNothingToClaim = errors.New("nothing to claim")
	ErrClaimLogFull   = errors.New("claim log full")
	ErrBadSnapshot    = errors.New("bad offline snapshot")
)

// RateBand is one segment of the offline window with a constant hourly rate.
type RateBand struct {
	StartAt     int64 `json:"start_at"`
	EndAt       int64 `json:"end_at"`
	RatePerHour int64 `json:"rate_per_hour"`
}

// OfflineConfig carries the rate base, the truncation limits and the claim log
// bound of one ledger.
type OfflineConfig struct {
	BaseRatePerHour   int64
	MaxOfflineSeconds int64
	MaxBandSeconds    int64
	MaxYield          int64
	ClockTolerance    int64
	ClaimLogLimit     int
	ApprovalCode      string
}

// OfflineSettlement is the outcome of closing one offline session.
type OfflineSettlement struct {
	OfflineSeconds int64
	Bands          []RateBand
	BandSeconds    []int64
	Produced       int64
	Watermark      int64
	Anomaly        bool
}

// ClaimReceipt is the response of one claim request.
type ClaimReceipt struct {
	RequestID string
	Amount    int64
	Total     int64
	Replay    bool
	Watermark int64
}

// OfflineStats reports cumulative counters and the current ledger occupancy.
type OfflineStats struct {
	Settlements int
	Claims      int
	Replays     int
	Rejected    int
	Anomalies   int
	Yielded     int64
	Claimed     int64
	Pending     int64
	Offline     bool
}

type upgradeMark struct {
	FinishAt    int64 `json:"finish_at"`
	RatePerHour int64 `json:"rate_per_hour"`
}

// OfflineYieldSettlement owns the offline window, the rate bands, the pending
// yield and the idempotent claim log of one player.
type OfflineYieldSettlement struct {
	mu            sync.Mutex
	cfg           OfflineConfig
	offline       bool
	offlineAt     int64
	watermark     int64
	upgrades      []upgradeMark
	bands         []RateBand
	bandSeconds   []int64
	pending       int64
	anomaly       bool
	anomalyReason string
	claimOrder    []string
	claims        map[string]ClaimReceipt
	claimedTotal  int64
	stats         OfflineStats
}

// NewOfflineYieldSettlement builds an idle ledger with an empty claim log.
func NewOfflineYieldSettlement(cfg OfflineConfig) *OfflineYieldSettlement {
	return &OfflineYieldSettlement{cfg: cfg, claims: make(map[string]ClaimReceipt)}
}

// Config returns the limits the ledger was built with.
func (l *OfflineYieldSettlement) Config() OfflineConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// StartOffline records the logout server time and resets the band snapshot.
func (l *OfflineYieldSettlement) StartOffline(serverNow int64) error {
	return errNotImplemented
}

// ScheduleUpgrade registers one building finish time and its new hourly rate
// for the active offline window.
func (l *OfflineYieldSettlement) ScheduleUpgrade(finishAt int64, ratePerHour int64) error {
	return errNotImplemented
}

// CloseOffline settles the offline window using server time only.
func (l *OfflineYieldSettlement) CloseOffline(serverNow int64) (OfflineSettlement, error) {
	return OfflineSettlement{}, errNotImplemented
}

// PendingYield returns the yield waiting to be claimed.
func (l *OfflineYieldSettlement) PendingYield() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// Claim moves the whole pending balance into resources exactly once per
// request identifier.
func (l *OfflineYieldSettlement) Claim(requestID string, serverNow int64) (ClaimReceipt, error) {
	return ClaimReceipt{}, errNotImplemented
}

// Watermark returns the highest server time observed so far.
func (l *OfflineYieldSettlement) Watermark() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return 0
}

// AnomalyFlag reports the anomaly state and its reason.
func (l *OfflineYieldSettlement) AnomalyFlag() (bool, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return false, ""
}

// ClearAnomaly removes the anomaly flag after manual approval.
func (l *OfflineYieldSettlement) ClearAnomaly(approval string) error {
	return errNotImplemented
}

// Bands returns the rate bands of the last settlement.
func (l *OfflineYieldSettlement) Bands() []RateBand {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// BandDurations returns the billable seconds of the last settlement bands.
func (l *OfflineYieldSettlement) BandDurations() []int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return nil
}

// Stats reports cumulative counters and the current ledger occupancy.
func (l *OfflineYieldSettlement) Stats() OfflineStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return OfflineStats{}
}

// Snapshot exports the watermark, bands, pending yield, anomaly state, claim
// log and counters.
func (l *OfflineYieldSettlement) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the ledger state from a snapshot.
func (l *OfflineYieldSettlement) Restore(data []byte) error {
	return errNotImplemented
}

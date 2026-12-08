package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering drones, verifying broadcasts and
// isolating identities.
var (
	ErrInvalidConfig  = errors.New("invalid broadcast configuration")
	ErrInvalidRequest = errors.New("invalid broadcast request")
	ErrDroneExists    = errors.New("drone already registered")
	ErrDroneUnknown   = errors.New("drone not registered")
	ErrDroneBudget    = errors.New("drone budget exhausted")
	ErrOperator       = errors.New("operator does not match the registration")
	ErrSignature      = errors.New("signature chain not trusted")
	ErrStale          = errors.New("broadcast outside the freshness window")
	ErrReplay         = errors.New("broadcast sequence already seen")
	ErrRateLimited    = errors.New("broadcast rate budget exhausted")
	ErrVerifyBudget   = errors.New("verification budget exhausted")
	ErrIsolated       = errors.New("identity is isolated")
	ErrBadSnapshot    = errors.New("malformed remote id snapshot")
)

// BroadcastConfig carries the drone, rate, freshness, jump and budget limits.
type BroadcastConfig struct {
	MaxDrones        int
	WindowSpan       int64
	MaxMessages      int
	VerifyBudget     int
	FreshnessSeconds int64
	JumpLimit        int
	IsolationSeconds int64
}

// DroneSpec is the registered model and speed limit of one drone.
type DroneSpec struct {
	Model       string
	MaxSpeedMPS float64
}

// BroadcastMessage is one received remote identification message.
type BroadcastMessage struct {
	DroneID        string
	OperatorID     string
	Seq            uint64
	SentAt         int64
	Lat            float64
	Lon            float64
	SignatureValid bool
	AnchorGen      string
}

// BroadcastVerdict is the decision for one received message.
type BroadcastVerdict struct {
	DroneID  string
	Accepted bool
	Reason   string
	SpeedMPS float64
	Jump     bool
	Isolated bool
	Notified bool
}

// DroneState is the current tracking state of one registered drone.
type DroneState struct {
	DroneID    string
	OperatorID string
	Model      string
	MaxSpeed   float64
	LastSeq    uint64
	LastLat    float64
	LastLon    float64
	LastAt     int64
	Jumps      int
	State      string
	AnchorGen  string
}

// IsolationNotice is one notification sent to the registrar.
type IsolationNotice struct {
	DroneID    string
	OperatorID string
	Reason     string
	At         int64
}

// BroadcastStats reports the accumulated counters of the receiver.
type BroadcastStats struct {
	Drones          int
	Received        int
	Accepted        int
	Replays         int
	SignatureDenied int
	OperatorDenied  int
	Jumps           int
	Isolated        int
	RateLimited     int
	VerifyDenied    int
	Notifications   int
}

// RemoteIdBroadcast owns the registrations, the tracking states and the
// trust anchor used for signature chain checks.
type RemoteIdBroadcast struct {
	cfg BroadcastConfig
	mu  sync.Mutex
}

// NewRemoteIdBroadcast builds an empty receiver with the given limits.
func NewRemoteIdBroadcast(cfg BroadcastConfig) *RemoteIdBroadcast {
	return &RemoteIdBroadcast{cfg: cfg}
}

// Config returns the limits the receiver was built with.
func (g *RemoteIdBroadcast) Config() BroadcastConfig {
	return g.cfg
}

// RegisterDrone binds a drone identity to an operator and a speed limit.
func (g *RemoteIdBroadcast) RegisterDrone(droneID, operatorID string, spec DroneSpec) error {
	return errNotImplemented
}

// RemoveDrone removes one registration.
func (g *RemoteIdBroadcast) RemoveDrone(droneID string) error {
	return errNotImplemented
}

// SetTrustAnchor publishes the trust anchor generation used for signature
// chain checks.
func (g *RemoteIdBroadcast) SetTrustAnchor(gen string) error {
	return errNotImplemented
}

// TrustAnchor returns the published trust anchor generation.
func (g *RemoteIdBroadcast) TrustAnchor() string {
	return ""
}

// Receive verifies one broadcast and returns its verdict.
func (g *RemoteIdBroadcast) Receive(msg BroadcastMessage, now int64) (BroadcastVerdict, error) {
	return BroadcastVerdict{}, errNotImplemented
}

// DroneState returns the tracking state of one drone.
func (g *RemoteIdBroadcast) DroneState(droneID string) (DroneState, bool) {
	return DroneState{}, false
}

// Notifications returns the isolation notices in notification order.
func (g *RemoteIdBroadcast) Notifications() []IsolationNotice {
	return nil
}

// IsolateDrone isolates one identity and notifies the registrar.
func (g *RemoteIdBroadcast) IsolateDrone(droneID string, now int64) error {
	return errNotImplemented
}

// Stats reports the accumulated counters.
func (g *RemoteIdBroadcast) Stats() BroadcastStats {
	return BroadcastStats{}
}

// Snapshot exports the registrations, the tracking states and the anchor.
func (g *RemoteIdBroadcast) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole receiver state from a snapshot.
func (g *RemoteIdBroadcast) Restore(data []byte) error {
	return errNotImplemented
}

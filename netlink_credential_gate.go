package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while receiving requests and walking dump batches.
var (
	ErrInvalidRequest   = errors.New("invalid netlink request")
	ErrPortInUse        = errors.New("port identifier already bound")
	ErrSocketNotFound   = errors.New("socket not found")
	ErrSocketClosed     = errors.New("socket closed")
	ErrSocketBudget     = errors.New("socket budget exhausted")
	ErrSourceUnknown    = errors.New("request source is not trusted")
	ErrCapabilityDenied = errors.New("required capability missing")
	ErrRequestNotFound  = errors.New("request not found")
	ErrRequestBudget    = errors.New("request budget exhausted")
	ErrSequenceReplay   = errors.New("sequence already used")
	ErrSequenceGap      = errors.New("sequence gap detected")
	ErrDumpNotFound     = errors.New("dump not found")
	ErrDumpInvalid      = errors.New("dump invalidated")
	ErrDumpDone         = errors.New("dump already finished")
	ErrBatchOrder       = errors.New("dump batch out of order")
	ErrBatchBudget      = errors.New("dump batch budget exhausted")
	ErrProtocol         = errors.New("end marker appeared before the last batch")
	ErrBadSnapshot      = errors.New("malformed gate snapshot")
)

// GateConfig bounds sockets, requests and dump batches. A non-positive bound
// means no limit.
type GateConfig struct {
	MaxSockets     int
	MaxRequests    int
	MaxDumpBatches int
}

// Capability is one bit of the sender capability mask.
type Capability uint32

const (
	CapNetAdmin Capability = 1 << iota
	CapNetRaw
	CapSysAdmin
)

// Credential is the sender identity attached by the kernel side of the gate.
type Credential struct {
	PID       int
	UID       uint32
	GID       uint32
	Namespace string
}

// Sender pairs one kernel credential with the capability mask it was granted.
type Sender struct {
	Cred Credential
	Caps Capability
}

// SocketID identifies one bound netlink socket.
type SocketID uint64

// RequestID identifies one received request.
type RequestID uint64

// DumpID identifies one multi-batch dump.
type DumpID uint64

// RequestInfo is the recorded ledger entry of one request.
type RequestInfo struct {
	ID         RequestID
	Socket     SocketID
	PortID     uint32
	Sequence   uint32
	Sender     Credential
	Caps       Capability
	Kind       string
	Generation int
	Authorized bool
}

// DumpInfo records the creation generation and batch cursor of one dump.
type DumpInfo struct {
	ID         DumpID
	Socket     SocketID
	Generation int
	Batches    int
	NextBatch  int
	Done       bool
}

// DumpBatch is one segment returned by NextBatch.
type DumpBatch struct {
	Dump  DumpID
	Batch int
	Entry string
	End   bool
}

// GateStats reports socket, request and dump counters.
type GateStats struct {
	Sockets       int
	Requests      int
	Authorized    int
	Dumps         int
	Batches       int
	ClosedSockets int
	Replays       int
	Gaps          int
	Rejections    int
}

// NetlinkCredentialGate owns bound sockets, the request ledger and the dump
// cursors. Only kernel attached credentials are trusted.
type NetlinkCredentialGate struct {
	cfg GateConfig

	mu sync.Mutex
}

// NewNetlinkCredentialGate builds an empty gate with the given bounds.
func NewNetlinkCredentialGate(cfg GateConfig) *NetlinkCredentialGate {
	return &NetlinkCredentialGate{cfg: cfg}
}

// Config returns the bounds the gate was built with.
func (g *NetlinkCredentialGate) Config() GateConfig {
	return g.cfg
}

// BindSocket binds one port identifier inside a peer namespace.
func (g *NetlinkCredentialGate) BindSocket(portID uint32, namespace string) (SocketID, error) {
	return 0, errNotImplemented
}

// RegisterSender records the kernel attached credential of one peer.
func (g *NetlinkCredentialGate) RegisterSender(socket SocketID, sender Sender) error {
	return errNotImplemented
}

// SubmitRequest records one request with an atomically allocated sequence
// number. The claimed credential is never trusted.
func (g *NetlinkCredentialGate) SubmitRequest(socket SocketID, sequence uint32, kind string, payload []byte, claimed *Credential) (RequestID, error) {
	return 0, errNotImplemented
}

// Authorize checks that the recorded source still owns the port and holds the
// required capability.
func (g *NetlinkCredentialGate) Authorize(req RequestID, need Capability) error {
	return errNotImplemented
}

// CreateDump snapshots the entries of one multi-batch dump.
func (g *NetlinkCredentialGate) CreateDump(socket SocketID, entries []string) (DumpID, error) {
	return 0, errNotImplemented
}

// NextBatch returns one dump batch in strictly increasing order.
func (g *NetlinkCredentialGate) NextBatch(dump DumpID, batch int, expectEnd bool) (DumpBatch, error) {
	return DumpBatch{}, errNotImplemented
}

// CloseSocket ends one socket and invalidates its dumps.
func (g *NetlinkCredentialGate) CloseSocket(socket SocketID) error {
	return errNotImplemented
}

// LookupRequest returns one recorded request.
func (g *NetlinkCredentialGate) LookupRequest(req RequestID) (RequestInfo, error) {
	return RequestInfo{}, errNotImplemented
}

// LookupDump returns one dump cursor.
func (g *NetlinkCredentialGate) LookupDump(dump DumpID) (DumpInfo, error) {
	return DumpInfo{}, errNotImplemented
}

// Stats reports socket, request and dump counters.
func (g *NetlinkCredentialGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports sockets, credentials, request ledger and dump cursors.
func (g *NetlinkCredentialGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *NetlinkCredentialGate) Restore(data []byte) error {
	return errNotImplemented
}

package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
)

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

// CheckStep is one ordered verification step on the authorization path.
type CheckStep struct {
	Seq    int    `json:"seq"`
	Phase  string `json:"phase"`
	Name   string `json:"name"`
	Result string `json:"result"`
	Detail string `json:"detail"`
}

// CheckTracer receives the three-step authorization decision trace.
type CheckTracer interface {
	RecordCheckStep(step CheckStep)
}

// CheckTracerFunc adapts a function to CheckTracer.
type CheckTracerFunc func(step CheckStep)

// RecordCheckStep implements CheckTracer.
func (f CheckTracerFunc) RecordCheckStep(step CheckStep) { f(step) }

const (
	snapshotMagic   = "gsb/batch68-go-safety-sys-08/netlink-credential-gate"
	snapshotVersion = 1
	initialGen      = 1
	initialSequence = uint32(1)
)

type socketRecord struct {
	ID            SocketID            `json:"id"`
	PortID        uint32              `json:"port_id"`
	Namespace     string              `json:"namespace"`
	Generation    int                 `json:"generation"`
	Active        bool                `json:"active"`
	NextSequence  uint32              `json:"next_sequence"`
	UsedSequences map[uint32]struct{} `json:"used_sequences,omitempty"`
	Sender        *Sender             `json:"sender,omitempty"`
}

type requestRecord struct {
	Info RequestInfo `json:"info"`
}

type dumpRecord struct {
	Info    DumpInfo `json:"info"`
	Entries []string `json:"entries"`
	Invalid bool     `json:"invalid"`
}

type runtimeCounters struct {
	Batches    int
	Replays    int
	Gaps       int
	Rejections int
}

type snapshotFile struct {
	Magic           string                       `json:"magic"`
	Version         int                          `json:"version"`
	Config          GateConfig                   `json:"config"`
	NextSocketID    SocketID                     `json:"next_socket_id"`
	NextRequestID   RequestID                    `json:"next_request_id"`
	NextDumpID      DumpID                       `json:"next_dump_id"`
	PortGenerations map[string]int               `json:"port_generations"`
	ActivePorts     map[string]SocketID          `json:"active_ports"`
	Sockets         map[SocketID]*socketRecord   `json:"sockets"`
	Requests        map[RequestID]*requestRecord `json:"requests"`
	Dumps           map[DumpID]*dumpRecord       `json:"dumps"`
}

// NetlinkCredentialGate owns bound sockets, the request ledger and the dump
// cursors. Only kernel attached credentials are trusted.
type NetlinkCredentialGate struct {
	cfg GateConfig

	mu sync.Mutex

	nextSocketID  SocketID
	nextRequestID RequestID
	nextDumpID    DumpID

	activePorts     map[string]SocketID
	portGenerations map[string]int
	sockets         map[SocketID]*socketRecord
	requests        map[RequestID]*requestRecord
	dumps           map[DumpID]*dumpRecord

	counters runtimeCounters
	tracer   CheckTracer
}

// NewNetlinkCredentialGate builds an empty gate with the given bounds.
func NewNetlinkCredentialGate(cfg GateConfig) *NetlinkCredentialGate {
	return &NetlinkCredentialGate{
		cfg:             cfg,
		nextSocketID:    1,
		nextRequestID:   1,
		nextDumpID:      1,
		activePorts:     make(map[string]SocketID),
		portGenerations: make(map[string]int),
		sockets:         make(map[SocketID]*socketRecord),
		requests:        make(map[RequestID]*requestRecord),
		dumps:           make(map[DumpID]*dumpRecord),
	}
}

// SetCheckTracer installs an optional sink for ordered verification traces.
func (g *NetlinkCredentialGate) SetCheckTracer(tracer CheckTracer) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tracer = tracer
}

// Config returns the bounds the gate was built with.
func (g *NetlinkCredentialGate) Config() GateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

func portBindingKey(namespace string, portID uint32) string {
	return strconv.Quote(namespace) + ":" + strconv.FormatUint(uint64(portID), 10)
}

func sameCredential(left, right Credential) bool {
	return left == right
}

func (g *NetlinkCredentialGate) recordStepLocked(seq int, name, result, detail string) {
	if g.tracer == nil {
		return
	}
	g.tracer.RecordCheckStep(CheckStep{
		Seq:    seq,
		Phase:  "authorize",
		Name:   name,
		Result: result,
		Detail: detail,
	})
}

func (g *NetlinkCredentialGate) tracefLocked(seq int, name, result, format string, args ...any) {
	if g.tracer == nil {
		return
	}
	g.recordStepLocked(seq, name, result, fmt.Sprintf(format, args...))
}

func (g *NetlinkCredentialGate) invalidateSocketDumpsLocked(socket SocketID) {
	for _, dump := range g.dumps {
		if dump.Info.Socket == socket {
			dump.Invalid = true
		}
	}
}

// BindSocket binds one port identifier inside a peer namespace.
func (g *NetlinkCredentialGate) BindSocket(portID uint32, namespace string) (SocketID, error) {
	if portID == 0 || namespace == "" {
		return 0, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.cfg.MaxSockets > 0 && len(g.activePorts) >= g.cfg.MaxSockets {
		return 0, ErrSocketBudget
	}

	key := portBindingKey(namespace, portID)
	if _, occupied := g.activePorts[key]; occupied {
		return 0, ErrPortInUse
	}

	generation := g.portGenerations[key] + initialGen
	g.portGenerations[key] = generation

	socketID := g.nextSocketID
	g.nextSocketID++

	g.sockets[socketID] = &socketRecord{
		ID:            socketID,
		PortID:        portID,
		Namespace:     namespace,
		Generation:    generation,
		Active:        true,
		NextSequence:  initialSequence,
		UsedSequences: make(map[uint32]struct{}),
	}
	g.activePorts[key] = socketID

	return socketID, nil
}

// RegisterSender records the kernel attached credential of one peer.
func (g *NetlinkCredentialGate) RegisterSender(socketID SocketID, sender Sender) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	socket := g.sockets[socketID]
	if socket == nil {
		return ErrSocketNotFound
	}
	if !socket.Active {
		return ErrSocketClosed
	}

	credential := sender.Cred
	if credential.PID <= 0 {
		return ErrInvalidRequest
	}
	if credential.Namespace != socket.Namespace {
		g.counters.Rejections++
		return ErrSourceUnknown
	}

	socket.Sender = &Sender{Cred: credential, Caps: sender.Caps}
	return nil
}

// SubmitRequest records one request with an atomically checked sequence
// number. The claimed credential is never trusted; a non-nil inconsistent
// claim is itself a forged source attempt.
func (g *NetlinkCredentialGate) SubmitRequest(socketID SocketID, sequence uint32, kind string, payload []byte, claimed *Credential) (RequestID, error) {
	if kind == "" || len(payload) == 0 {
		return 0, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	socket := g.sockets[socketID]
	if socket == nil {
		return 0, ErrSocketNotFound
	}
	if !socket.Active {
		return 0, ErrSocketClosed
	}
	if socket.Sender == nil {
		g.counters.Rejections++
		return 0, ErrSourceUnknown
	}

	kernelCredential := socket.Sender.Cred
	if claimed != nil && !sameCredential(*claimed, kernelCredential) {
		g.counters.Rejections++
		return 0, ErrSourceUnknown
	}

	if g.cfg.MaxRequests > 0 && len(g.requests) >= g.cfg.MaxRequests {
		g.counters.Rejections++
		return 0, ErrRequestBudget
	}

	if socket.UsedSequences == nil {
		socket.UsedSequences = make(map[uint32]struct{})
	}
	if _, used := socket.UsedSequences[sequence]; used {
		g.counters.Replays++
		g.counters.Rejections++
		return 0, ErrSequenceReplay
	}
	if sequence != socket.NextSequence {
		g.counters.Gaps++
		g.counters.Rejections++
		g.invalidateSocketDumpsLocked(socketID)
		return 0, ErrSequenceGap
	}

	requestID := g.nextRequestID
	g.nextRequestID++

	info := RequestInfo{
		ID:         requestID,
		Socket:     socketID,
		PortID:     socket.PortID,
		Sequence:   sequence,
		Sender:     kernelCredential,
		Caps:       socket.Sender.Caps,
		Kind:       kind,
		Generation: socket.Generation,
	}
	g.requests[requestID] = &requestRecord{Info: info}

	socket.UsedSequences[sequence] = struct{}{}
	socket.NextSequence = sequence + 1

	return requestID, nil
}

// Authorize checks the three binding facts in O(1) cached lookups: current
// port generation, kernel source identity/namespace, and capability subset.
func (g *NetlinkCredentialGate) Authorize(requestID RequestID, need Capability) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record := g.requests[requestID]
	if record == nil {
		g.counters.Rejections++
		g.recordStepLocked(1, "request-ledger", "deny", "request identifier is absent from the ledger")
		return ErrRequestNotFound
	}
	request := record.Info

	socket := g.sockets[request.Socket]
	key := portBindingKey(request.Sender.Namespace, request.PortID)
	generationCurrent := socket != nil &&
		socket.Active &&
		socket.ID == request.Socket &&
		socket.PortID == request.PortID &&
		socket.Namespace == request.Sender.Namespace &&
		socket.Generation == request.Generation &&
		g.activePorts[key] == socket.ID &&
		g.portGenerations[key] == request.Generation
	if !generationCurrent {
		g.counters.Rejections++
		g.tracefLocked(1, "port-generation-cache", "deny",
			"request port %d generation %d is not the active binding", request.PortID, request.Generation)
		return ErrSourceUnknown
	}
	g.tracefLocked(1, "port-generation-cache", "allow",
		"socket %d owns port %d namespace %q generation %d", socket.ID, socket.PortID, socket.Namespace, socket.Generation)

	if socket.Sender == nil ||
		socket.Sender.Cred.Namespace != socket.Namespace ||
		!sameCredential(socket.Sender.Cred, request.Sender) {
		g.counters.Rejections++
		g.recordStepLocked(2, "kernel-source-binding", "deny", "recorded kernel credential does not match the active socket source")
		return ErrSourceUnknown
	}
	g.tracefLocked(2, "kernel-source-binding", "allow",
		"kernel PID %d UID %d namespace %q", request.Sender.PID, request.Sender.UID, request.Sender.Namespace)

	if request.Caps&need != need {
		g.counters.Rejections++
		g.tracefLocked(3, "capability-mask", "deny",
			"caps %#x lacks required %#x", uint32(request.Caps), uint32(need))
		return ErrCapabilityDenied
	}
	g.tracefLocked(3, "capability-mask", "allow",
		"caps %#x contains required %#x", uint32(request.Caps), uint32(need))

	record.Info.Authorized = true
	return nil
}

// CreateDump snapshots the entries of one multi-batch dump.
func (g *NetlinkCredentialGate) CreateDump(socketID SocketID, entries []string) (DumpID, error) {
	if len(entries) == 0 {
		return 0, ErrInvalidRequest
	}
	if g.cfg.MaxDumpBatches > 0 && len(entries) > g.cfg.MaxDumpBatches {
		return 0, ErrBatchBudget
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	socket := g.sockets[socketID]
	if socket == nil {
		return 0, ErrSocketNotFound
	}
	if !socket.Active {
		return 0, ErrSocketClosed
	}

	dumpID := g.nextDumpID
	g.nextDumpID++

	snapshotEntries := append([]string(nil), entries...)
	dump := &dumpRecord{
		Info: DumpInfo{
			ID:         dumpID,
			Socket:     socketID,
			Generation: socket.Generation,
			Batches:    len(snapshotEntries),
			NextBatch:  1,
		},
		Entries: snapshotEntries,
	}
	g.dumps[dumpID] = dump

	return dumpID, nil
}

// NextBatch returns one dump batch in strictly increasing order.
func (g *NetlinkCredentialGate) NextBatch(dumpID DumpID, batch int, expectEnd bool) (DumpBatch, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	dump := g.dumps[dumpID]
	if dump == nil {
		return DumpBatch{}, ErrDumpNotFound
	}
	if dump.Info.Done {
		return DumpBatch{}, ErrDumpDone
	}
	if dump.Invalid {
		g.counters.Rejections++
		return DumpBatch{}, ErrDumpInvalid
	}
	if batch != dump.Info.NextBatch {
		g.counters.Rejections++
		return DumpBatch{}, ErrBatchOrder
	}

	total := dump.Info.Batches
	if batch < 1 || batch > total {
		g.counters.Rejections++
		return DumpBatch{}, ErrBatchOrder
	}
	if expectEnd && batch != total {
		g.counters.Rejections++
		return DumpBatch{}, ErrProtocol
	}

	isLast := batch == total
	entry := dump.Entries[batch-1]
	dump.Info.NextBatch = batch + 1
	if isLast {
		dump.Info.Done = true
	}
	g.counters.Batches++

	return DumpBatch{
		Dump:  dumpID,
		Batch: batch,
		Entry: entry,
		End:   isLast,
	}, nil
}

// CloseSocket ends one socket and invalidates its dumps.
func (g *NetlinkCredentialGate) CloseSocket(socketID SocketID) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	socket := g.sockets[socketID]
	if socket == nil {
		return ErrSocketNotFound
	}
	if !socket.Active {
		return ErrSocketClosed
	}

	socket.Active = false
	key := portBindingKey(socket.Namespace, socket.PortID)
	delete(g.activePorts, key)
	g.invalidateSocketDumpsLocked(socketID)

	return nil
}

// LookupRequest returns one recorded request.
func (g *NetlinkCredentialGate) LookupRequest(requestID RequestID) (RequestInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record := g.requests[requestID]
	if record == nil {
		return RequestInfo{}, ErrRequestNotFound
	}
	return record.Info, nil
}

// LookupDump returns one dump cursor.
func (g *NetlinkCredentialGate) LookupDump(dumpID DumpID) (DumpInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	dump := g.dumps[dumpID]
	if dump == nil {
		return DumpInfo{}, ErrDumpNotFound
	}
	return dump.Info, nil
}

// Stats reports current ledger cardinality plus process-local rejection and
// batch counters. Entity counts are derived from the restored ledger.
func (g *NetlinkCredentialGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GateStats{
		Sockets:    len(g.sockets),
		Requests:   len(g.requests),
		Dumps:      len(g.dumps),
		Batches:    g.counters.Batches,
		Replays:    g.counters.Replays,
		Gaps:       g.counters.Gaps,
		Rejections: g.counters.Rejections,
	}
	for _, socket := range g.sockets {
		if !socket.Active {
			stats.ClosedSockets++
		}
	}
	for _, request := range g.requests {
		if request.Info.Authorized {
			stats.Authorized++
		}
	}
	return stats
}

// Snapshot exports sockets, credentials, request ledger and dump cursors.
func (g *NetlinkCredentialGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := snapshotFile{
		Magic:           snapshotMagic,
		Version:         snapshotVersion,
		Config:          g.cfg,
		NextSocketID:    g.nextSocketID,
		NextRequestID:   g.nextRequestID,
		NextDumpID:      g.nextDumpID,
		PortGenerations: g.portGenerations,
		ActivePorts:     g.activePorts,
		Sockets:         g.sockets,
		Requests:        g.requests,
		Dumps:           g.dumps,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

func validateSnapshot(snapshot *snapshotFile) error {
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.NextSocketID == 0 || snapshot.NextRequestID == 0 || snapshot.NextDumpID == 0 {
		return ErrBadSnapshot
	}

	for socketID, socket := range snapshot.Sockets {
		if socket == nil || socket.ID != socketID || socket.PortID == 0 || socket.Namespace == "" || socket.Generation < initialGen {
			return ErrBadSnapshot
		}
		key := portBindingKey(socket.Namespace, socket.PortID)
		if snapshot.PortGenerations[key] < socket.Generation {
			return ErrBadSnapshot
		}
		if socket.Active && snapshot.ActivePorts[key] != socketID {
			return ErrBadSnapshot
		}
		if !socket.Active && snapshot.ActivePorts[key] == socketID {
			return ErrBadSnapshot
		}
	}

	for key, socketID := range snapshot.ActivePorts {
		socket := snapshot.Sockets[socketID]
		if socket == nil || !socket.Active || portBindingKey(socket.Namespace, socket.PortID) != key {
			return ErrBadSnapshot
		}
	}

	for requestID, request := range snapshot.Requests {
		if request == nil || request.Info.ID != requestID {
			return ErrBadSnapshot
		}
		socket := snapshot.Sockets[request.Info.Socket]
		if socket == nil {
			return ErrBadSnapshot
		}
		if request.Info.PortID != socket.PortID ||
			request.Info.Generation != socket.Generation ||
			request.Info.Sender.Namespace != socket.Namespace {
			return ErrBadSnapshot
		}
	}

	for dumpID, dump := range snapshot.Dumps {
		if dump == nil || dump.Info.ID != dumpID {
			return ErrBadSnapshot
		}
		socket := snapshot.Sockets[dump.Info.Socket]
		if socket == nil || dump.Info.Generation != socket.Generation {
			return ErrBadSnapshot
		}
		if dump.Info.Batches != len(dump.Entries) || dump.Info.Batches <= 0 {
			return ErrBadSnapshot
		}
		next := dump.Info.NextBatch
		if next < 1 || next > dump.Info.Batches+1 {
			return ErrBadSnapshot
		}
		if dump.Info.Done && next != dump.Info.Batches+1 {
			return ErrBadSnapshot
		}
		if !dump.Info.Done && next > dump.Info.Batches {
			return ErrBadSnapshot
		}
	}

	return nil
}

// Restore replaces the whole gate state from a snapshot. Decoding and
// validation complete before the live state is replaced.
func (g *NetlinkCredentialGate) Restore(data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("%w: empty snapshot", ErrBadSnapshot)
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.cfg = snapshot.Config
	g.nextSocketID = snapshot.NextSocketID
	g.nextRequestID = snapshot.NextRequestID
	g.nextDumpID = snapshot.NextDumpID
	g.activePorts = snapshot.ActivePorts
	g.portGenerations = snapshot.PortGenerations
	g.sockets = snapshot.Sockets
	g.requests = snapshot.Requests
	g.dumps = snapshot.Dumps
	g.counters = runtimeCounters{}

	return nil
}

package task

// Attach registers one connection on a shard and gives it the attached
// state.
func (p *ReadyDispatchPlane) Attach(socketID string, shardID int) (Socket, error) {
	return Socket{}, errNotImplemented
}

// ArmInterest replaces the interest mask of one socket and advances its
// epoch.
func (p *ReadyDispatchPlane) ArmInterest(socketID string, mask uint32) (Socket, error) {
	return Socket{}, errNotImplemented
}

// Signal merges one readiness mask into the pending bit of a socket. Repeated
// signals on the same socket stay one pending item.
func (p *ReadyDispatchPlane) Signal(socketID string, mask uint32) (ReadyBit, error) {
	return ReadyBit{}, errNotImplemented
}

// Disarm clears the interest and pending readiness of one socket and fences
// every readiness bit from the previous epoch.
func (p *ReadyDispatchPlane) Disarm(socketID string) (Socket, error) {
	return Socket{}, errNotImplemented
}

// Detach removes one socket and discards its pending readiness.
func (p *ReadyDispatchPlane) Detach(socketID string) (Socket, error) {
	return Socket{}, errNotImplemented
}

// SocketState returns the public view of one socket.
func (p *ReadyDispatchPlane) SocketState(socketID string) (Socket, bool) {
	return Socket{}, false
}

// InterestOf reports the armed interest mask of one socket.
func (p *ReadyDispatchPlane) InterestOf(socketID string) uint32 {
	return 0
}

// PendingCount reports how many sockets on one shard have a pending ready
// bit.
func (p *ReadyDispatchPlane) PendingCount(shardID int) int {
	return 0
}

// ShardCount reports how many shards currently hold ready sockets.
func (p *ReadyDispatchPlane) ShardCount() int {
	return 0
}

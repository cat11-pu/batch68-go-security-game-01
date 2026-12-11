package task

// ActivateGeneration starts a new hash parameter generation with the given
// cost. The previous active generation moves to draining, and stale credentials
// are queued for re-encryption up to the queue watermark.
func (q *RehashQueue) ActivateGeneration(cost int) (GenerationView, error) {
	return GenerationView{}, errNotImplemented
}

// RetireGeneration retires one draining parameter generation and drops the
// queue entries that still target it.
func (q *RehashQueue) RetireGeneration(gen uint64) error {
	return errNotImplemented
}

// Generation returns the public view of one parameter generation.
func (q *RehashQueue) Generation(gen uint64) (GenerationView, bool) {
	return GenerationView{}, false
}

// Generations lists every retained parameter generation in ascending order.
func (q *RehashQueue) Generations() []GenerationView {
	return nil
}

// GenerationCount reports how many parameter generations are retained.
func (q *RehashQueue) GenerationCount() int {
	return 0
}

// EnqueueStale queues the credentials that still carry one older parameter
// generation and are not queued yet. It fails when the queue watermark would be
// exceeded.
func (q *RehashQueue) EnqueueStale(gen uint64) (int, error) {
	return 0, errNotImplemented
}

// AccountGeneration reports the parameter generation of one credential.
func (q *RehashQueue) AccountGeneration(account string) (uint64, bool) {
	return 0, false
}

// QueueDepth reports how many credentials wait in the re-encryption queue.
func (q *RehashQueue) QueueDepth() int {
	return 0
}

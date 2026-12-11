package task

// ActivateGeneration starts a new hash parameter generation with the given
// cost. The previous active generation moves to draining, and stale credentials
// are queued for re-encryption up to the queue watermark.
func (q *RehashQueue) ActivateGeneration(cost int) (GenerationView, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if cost <= 0 {
		q.stats.Rejected++
		return GenerationView{}, ErrInvalidArgument
	}
	if len(q.generations) >= q.limits.MaxGenerations {
		q.stats.Rejected++
		return GenerationView{}, ErrGenerationCap
	}
	previous, err := q.activeGeneration()
	if err != nil {
		q.stats.Rejected++
		return GenerationView{}, err
	}

	previous.state = GenerationDraining
	previous.view.State = GenerationDraining

	generation := q.gen + 1
	q.gen = generation
	q.activeGen = generation
	active := &generationEntry{
		view: GenerationView{
			Generation: generation,
			Cost:       cost,
			State:      GenerationActive,
		},
		state: GenerationActive,
	}
	q.generations[generation] = active
	q.seq++

	// Every non-frozen credential outside the new generation is now stale. The
	// state transition happens even for credentials that remain outside the
	// watermark, so later explicit enqueues see a coherent ledger.
	for _, credential := range q.order {
		if credential.view.Generation == generation || credential.frozen {
			continue
		}
		generationEntry := q.generations[credential.view.Generation]
		if generationEntry == nil || generationEntry.state == GenerationRetired {
			continue
		}
		credential.view.State = CredentialStale
	}

	queued := 0
	for _, credential := range q.order {
		if q.queueDepth >= q.limits.QueueWatermark {
			break
		}
		if credential.frozen || credential.queued != nil || credential.leasedBy != 0 || credential.view.Generation >= generation {
			continue
		}
		generationEntry := q.generations[credential.view.Generation]
		if generationEntry == nil || generationEntry.state == GenerationRetired {
			continue
		}
		credential.view.State = CredentialStale
		q.appendToQueueLocked(credential)
		queued++
	}

	view := active.view
	view.Queued = queued
	return view, nil
}

// RetireGeneration retires one draining parameter generation and drops the
// queue entries that still target it.
func (q *RehashQueue) RetireGeneration(gen uint64) error {
	q.mu.Lock()
	defer q.mu.Unlock()

	generation, ok := q.generations[gen]
	if !ok {
		q.stats.Rejected++
		return ErrGenerationUnknown
	}
	switch generation.state {
	case GenerationActive:
		q.stats.Rejected++
		return ErrGenerationActive
	case GenerationRetired:
		q.stats.Rejected++
		return ErrGenerationRetired
	case GenerationDraining:
	default:
		q.stats.Rejected++
		return ErrInvalidArgument
	}

	generation.state = GenerationRetired
	generation.view.State = GenerationRetired
	for node := q.queueHead; node != nil; {
		next := node.next
		if node.generation == gen {
			q.removeQueueNodeLocked(node)
		}
		node = next
	}
	generation.view.Queued = 0
	q.seq++
	return nil
}

// Generation returns the public view of one parameter generation.
func (q *RehashQueue) Generation(gen uint64) (GenerationView, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	generation, ok := q.generations[gen]
	if !ok {
		return GenerationView{}, false
	}
	return generation.view, true
}

// Generations lists every retained parameter generation in ascending order.
func (q *RehashQueue) Generations() []GenerationView {
	q.mu.Lock()
	defer q.mu.Unlock()
	return sortedGenerationViews(q.generations)
}

// GenerationCount reports how many parameter generations are retained.
func (q *RehashQueue) GenerationCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.generations)
}

// EnqueueStale queues the credentials that still carry one older parameter
// generation and are not queued yet. It fails when the queue watermark would be
// exceeded.
func (q *RehashQueue) EnqueueStale(gen uint64) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	generation, ok := q.generations[gen]
	if !ok {
		q.stats.Rejected++
		return 0, ErrGenerationUnknown
	}
	if generation.state == GenerationRetired {
		q.stats.Rejected++
		return 0, ErrGenerationRetired
	}
	if generation.state == GenerationActive {
		return 0, nil
	}

	eligible := make([]*credentialEntry, 0)
	for _, credential := range q.order {
		if credential.view.Generation != gen || credential.frozen || credential.queued != nil || credential.leasedBy != 0 {
			continue
		}
		eligible = append(eligible, credential)
	}
	if len(eligible) == 0 {
		return 0, nil
	}
	if q.queueDepth+len(eligible) > q.limits.QueueWatermark {
		q.stats.Rejected++
		return 0, ErrQueueWatermark
	}

	for _, credential := range eligible {
		credential.view.State = CredentialStale
		q.appendToQueueLocked(credential)
	}
	q.seq++
	return len(eligible), nil
}

// AccountGeneration reports the parameter generation of one credential.
func (q *RehashQueue) AccountGeneration(account string) (uint64, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	credential, ok := q.accounts[account]
	if !ok {
		return 0, false
	}
	return credential.view.Generation, true
}

// QueueDepth reports how many credentials wait in the re-encryption queue.
func (q *RehashQueue) QueueDepth() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.queueDepth
}

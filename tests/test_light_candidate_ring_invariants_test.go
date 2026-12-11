package task

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	impl "gsb/batch69-go-game-clustered-light-assign"
)

func TestRegressionRandomLedgerInvariants(t *testing.T) {
	r := impl.NewLightCandidateRing(impl.RingConfig{
		MaxLights:       8,
		ClusterCount:    4,
		RingDepth:       4,
		MaxScanPerDrain: 4,
	})
	rng := rand.New(rand.NewSource(69))
	nextID := 0

	for step := 0; step < 5000; step++ {
		switch rng.Intn(12) {
		case 0:
			id := fmt.Sprintf("l%d", nextID%12)
			nextID++
			_, _ = r.EnrollLight(id, 1+rng.Intn(100), rng.Intn(8))
		case 1:
			_ = r.RetireLight(fmt.Sprintf("l%d", rng.Intn(12)))
		case 2:
			_, _ = r.SetPriority(fmt.Sprintf("l%d", rng.Intn(12)), rng.Intn(10)-1)
		case 3:
			_, _ = r.OpenCut()
		case 4:
			_, _ = r.Publish(rng.Intn(6)-1, fmt.Sprintf("l%d", rng.Intn(12)))
		case 5:
			cut := r.CurrentCut()
			if rng.Intn(5) == 0 {
				cut++
			}
			_, _ = r.Drain(rng.Intn(6)-1, cut, rng.Intn(7)-1)
		case 6:
			clusterID := rng.Intn(6) - 1
			candidates := r.Candidates(clusterID)
			ticket := uint64(rng.Intn(20))
			if len(candidates) != 0 {
				ticket = candidates[rng.Intn(len(candidates))].Ticket
			}
			_, _ = r.DropCandidate(clusterID, ticket)
		case 7:
			r.PurgeStale()
		case 8:
			cfg := r.Limits()
			cfg.RingDepth = rng.Intn(7)
			cfg.ClusterCount = 2 + rng.Intn(4)
			cfg.MaxScanPerDrain = 1 + rng.Intn(4)
			_ = r.ApplyLimits(cfg)
		case 9:
			clusterID := rng.Intn(6) - 1
			_, _, _ = r.ClusterDepth(clusterID)
			_ = r.Candidates(clusterID)
			_, _ = r.Peek(clusterID)
		case 10:
			_, _ = r.Outstanding(fmt.Sprintf("l%d", rng.Intn(12)))
			_ = r.ListLights()
		case 11:
			data, err := r.ExportRing()
			if err != nil {
				t.Fatalf("step %d: ExportRing: %v", step, err)
			}
			stats := r.Stats()
			cut := r.CurrentCut()
			tickets := r.TicketTotal()
			lights := r.ListLights()
			candidates := allCandidates(r)
			if err := r.LoadRing(data); err != nil {
				t.Fatalf("step %d: LoadRing: %v", step, err)
			}
			if got := r.Stats(); got != stats {
				t.Fatalf("step %d: stats after load = %+v, want %+v", step, got, stats)
			}
			if got := r.CurrentCut(); got != cut || r.TicketTotal() != tickets {
				t.Fatalf("step %d: cut/tickets after load = %d/%d, want %d/%d", step, got, r.TicketTotal(), cut, tickets)
			}
			if got := r.ListLights(); !reflect.DeepEqual(got, lights) {
				t.Fatalf("step %d: lights after load = %+v, want %+v", step, got, lights)
			}
			if got := allCandidates(r); !reflect.DeepEqual(got, candidates) {
				t.Fatalf("step %d: candidates after load differ", step)
			}
		}
		checkLedgerInvariants(t, step, r)
	}
}

func allCandidates(r *impl.LightCandidateRing) [][]impl.CandidateView {
	cfg := r.Limits()
	candidates := make([][]impl.CandidateView, cfg.ClusterCount)
	for clusterID := 0; clusterID < cfg.ClusterCount; clusterID++ {
		candidates[clusterID] = r.Candidates(clusterID)
	}
	return candidates
}

func checkLedgerInvariants(t *testing.T, step int, r *impl.LightCandidateRing) {
	t.Helper()
	cfg := r.Limits()
	stats := r.Stats()
	cut := r.CurrentCut()
	tickets := r.TicketTotal()
	lights := r.ListLights()

	if stats.Lights != len(lights) {
		t.Fatalf("step %d: Stats.Lights = %d, want %d", step, stats.Lights, len(lights))
	}
	if stats.Enrolls-stats.Retires != len(lights) {
		t.Fatalf("step %d: enroll/retire ledger = %d-%d, lights = %d", step, stats.Enrolls, stats.Retires, len(lights))
	}
	if stats.Cuts != int64(cut) || stats.Publishes != tickets || stats.Issued != tickets {
		t.Fatalf("step %d: cut/publish ledger = cuts %d cut %d publishes %d issued %d tickets %d", step, stats.Cuts, cut, stats.Publishes, stats.Issued, tickets)
	}

	lightTickets := make(map[string]int, len(lights))
	seenTickets := make(map[uint64]struct{})
	seenPairs := make(map[struct {
		clusterID int
		lightID   string
	}]struct{})
	total := 0
	for clusterID := 0; clusterID < cfg.ClusterCount; clusterID++ {
		depth, capacity, ok := r.ClusterDepth(clusterID)
		if !ok || capacity != cfg.RingDepth {
			t.Fatalf("step %d: ClusterDepth(%d) = %d/%d/%v", step, clusterID, depth, capacity, ok)
		}
		candidates := r.Candidates(clusterID)
		if len(candidates) != depth || depth > capacity {
			t.Fatalf("step %d: cluster %d candidates=%d depth=%d capacity=%d", step, clusterID, len(candidates), depth, capacity)
		}
		for _, candidate := range candidates {
			if candidate.ClusterID != clusterID || candidate.Cut != cut {
				t.Fatalf("step %d: misplaced candidate %+v in cluster %d at cut %d", step, candidate, clusterID, cut)
			}
			if candidate.Ticket == 0 || candidate.Ticket > uint64(tickets) {
				t.Fatalf("step %d: ticket %d outside issued range %d", step, candidate.Ticket, tickets)
			}
			if _, exists := seenTickets[candidate.Ticket]; exists {
				t.Fatalf("step %d: duplicate ticket %d", step, candidate.Ticket)
			}
			seenTickets[candidate.Ticket] = struct{}{}
			pair := struct {
				clusterID int
				lightID   string
			}{clusterID, candidate.LightID}
			if _, exists := seenPairs[pair]; exists {
				t.Fatalf("step %d: duplicate light/cluster pair %+v", step, pair)
			}
			seenPairs[pair] = struct{}{}
			lightTickets[candidate.LightID]++
			total++
		}
	}
	if total != stats.Outstanding {
		t.Fatalf("step %d: candidates total %d, Stats.Outstanding %d", step, total, stats.Outstanding)
	}
	for _, light := range lights {
		if lightTickets[light.LightID] != light.Tickets {
			t.Fatalf("step %d: light %s tickets=%d, candidates=%d", step, light.LightID, light.Tickets, lightTickets[light.LightID])
		}
		if light.Publishes < int64(light.Tickets) || light.Publishes > tickets {
			t.Fatalf("step %d: light %s publishes=%d tickets=%d issued=%d", step, light.LightID, light.Publishes, light.Tickets, tickets)
		}
	}
}

// Package balancer implements backend-selection strategies.
package balancer

import (
	"sync"

	"github.com/loveroftheRussianQueen/goproxy/internal/backend"
)

// Balancer selects one alive backend from a pool for the next request.
// Implementations must be safe for concurrent use.
type Balancer interface {
	Next(backends []*backend.Backend) *backend.Backend
}

func aliveOnly(backends []*backend.Backend) []*backend.Backend {
	alive := make([]*backend.Backend, 0, len(backends))
	for _, b := range backends {
		if b.IsAlive() {
			alive = append(alive, b)
		}
	}
	return alive
}

// RoundRobin cycles through alive backends in order.
type RoundRobin struct {
	mu  sync.Mutex
	idx int
}

func NewRoundRobin() *RoundRobin { return &RoundRobin{idx: -1} }

func (r *RoundRobin) Next(backends []*backend.Backend) *backend.Backend {
	alive := aliveOnly(backends)
	if len(alive) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.idx = (r.idx + 1) % len(alive)
	return alive[r.idx]
}

// LeastConnections picks the alive backend with the fewest active connections.
type LeastConnections struct{}

func NewLeastConnections() *LeastConnections { return &LeastConnections{} }

func (LeastConnections) Next(backends []*backend.Backend) *backend.Backend {
	var best *backend.Backend
	var bestConns int64 = -1
	for _, b := range backends {
		if !b.IsAlive() {
			continue
		}
		c := b.ActiveConns()
		if bestConns == -1 || c < bestConns {
			best, bestConns = b, c
		}
	}
	return best
}

// WeightedRoundRobin implements nginx-style smooth weighted round-robin:
// each pick increases every backend's current weight by its configured
// weight, then hands out the backend with the highest current weight and
// decreases it by the sum of all weights. This distributes picks evenly
// over time instead of bursting the heaviest backend.
type WeightedRoundRobin struct {
	mu sync.Mutex
}

func NewWeightedRoundRobin() *WeightedRoundRobin { return &WeightedRoundRobin{} }

func (w *WeightedRoundRobin) Next(backends []*backend.Backend) *backend.Backend {
	alive := aliveOnly(backends)
	if len(alive) == 0 {
		return nil
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	var total int64
	var best *backend.Backend
	var bestWeight int64 = -1 << 62

	for _, b := range alive {
		total += int64(b.Weight)
		cw := b.AddCurrentWeight(int64(b.Weight))
		if cw > bestWeight {
			best, bestWeight = b, cw
		}
	}
	if best != nil {
		best.AddCurrentWeight(-total)
	}
	return best
}

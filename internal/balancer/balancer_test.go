package balancer

import (
	"sync"
	"testing"

	"github.com/loveroftheRussianQueen/goproxy/internal/backend"
)

func mustBackend(t *testing.T, rawURL string, weight int) *backend.Backend {
	t.Helper()
	b, err := backend.New(rawURL, weight)
	if err != nil {
		t.Fatalf("backend.New(%q): %v", rawURL, err)
	}
	return b
}

func TestRoundRobin_CyclesEvenly(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	b := mustBackend(t, "http://b", 1)
	c := mustBackend(t, "http://c", 1)
	backends := []*backend.Backend{a, b, c}

	rr := NewRoundRobin()
	counts := map[*backend.Backend]int{}
	for i := 0; i < 9; i++ {
		got := rr.Next(backends)
		if got == nil {
			t.Fatalf("Next returned nil at iteration %d", i)
		}
		counts[got]++
	}
	for _, b := range backends {
		if counts[b] != 3 {
			t.Errorf("backend %s: got %d picks, want 3", b, counts[b])
		}
	}
}

func TestRoundRobin_SkipsDeadBackends(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	b := mustBackend(t, "http://b", 1)
	b.SetAlive(false)
	backends := []*backend.Backend{a, b}

	rr := NewRoundRobin()
	for i := 0; i < 5; i++ {
		got := rr.Next(backends)
		if got != a {
			t.Fatalf("iteration %d: got %v, want backend a", i, got)
		}
	}
}

func TestRoundRobin_NoAliveBackends(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	a.SetAlive(false)
	rr := NewRoundRobin()
	if got := rr.Next([]*backend.Backend{a}); got != nil {
		t.Fatalf("got %v, want nil", got)
	}
}

func TestLeastConnections_PicksFewestConns(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	b := mustBackend(t, "http://b", 1)
	a.IncConns()
	a.IncConns()
	b.IncConns()

	lc := NewLeastConnections()
	got := lc.Next([]*backend.Backend{a, b})
	if got != b {
		t.Fatalf("got %v, want backend b (fewer conns)", got)
	}
}

func TestWeightedRoundRobin_RespectsWeightRatioOverTime(t *testing.T) {
	heavy := mustBackend(t, "http://heavy", 3)
	light := mustBackend(t, "http://light", 1)
	backends := []*backend.Backend{heavy, light}

	wrr := NewWeightedRoundRobin()
	counts := map[*backend.Backend]int{}
	const iterations = 400
	for i := 0; i < iterations; i++ {
		got := wrr.Next(backends)
		if got == nil {
			t.Fatalf("Next returned nil at iteration %d", i)
		}
		counts[got]++
	}

	ratio := float64(counts[heavy]) / float64(counts[light])
	if ratio < 2.7 || ratio > 3.3 {
		t.Errorf("heavy/light pick ratio = %.2f, want ~3.0 (heavy=%d light=%d)", ratio, counts[heavy], counts[light])
	}
}

func TestRoundRobin_ConcurrentUseIsRace_Free(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	b := mustBackend(t, "http://b", 1)
	backends := []*backend.Backend{a, b}
	rr := NewRoundRobin()

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				rr.Next(backends)
			}
		}()
	}
	wg.Wait()
}

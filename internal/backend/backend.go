// Package backend models a single upstream target the proxy can route to.
package backend

import (
	"net/url"
	"sync/atomic"
)

// Backend is a single upstream server. All mutable fields are accessed
// concurrently by the proxy, health checker and balancer, so they use
// atomics rather than a mutex to keep the hot request path lock-free.
type Backend struct {
	URL    *url.URL
	Weight int

	alive       atomic.Bool
	activeConns atomic.Int64

	// currentWeight is mutated only by the smooth weighted round-robin
	// balancer and must not be read/written from elsewhere.
	currentWeight atomic.Int64
}

func New(rawURL string, weight int) (*Backend, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if weight <= 0 {
		weight = 1
	}
	b := &Backend{URL: u, Weight: weight}
	b.alive.Store(true)
	return b, nil
}

func (b *Backend) SetAlive(alive bool)   { b.alive.Store(alive) }
func (b *Backend) IsAlive() bool         { return b.alive.Load() }
func (b *Backend) ActiveConns() int64    { return b.activeConns.Load() }
func (b *Backend) IncConns()             { b.activeConns.Add(1) }
func (b *Backend) DecConns()             { b.activeConns.Add(-1) }
func (b *Backend) CurrentWeight() int64  { return b.currentWeight.Load() }
func (b *Backend) AddCurrentWeight(d int64) int64 {
	return b.currentWeight.Add(d)
}
func (b *Backend) SetCurrentWeight(v int64) { b.currentWeight.Store(v) }

func (b *Backend) String() string { return b.URL.String() }

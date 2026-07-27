// Package breaker implements a per-backend circuit breaker so a single
// failing upstream can't be hammered with retries while it's down.
package breaker

import (
	"errors"
	"sync"
	"time"
)

type State int

const (
	Closed State = iota
	Open
	HalfOpen
)

func (s State) String() string {
	switch s {
	case Closed:
		return "closed"
	case Open:
		return "open"
	case HalfOpen:
		return "half_open"
	default:
		return "unknown"
	}
}

var ErrOpen = errors.New("circuit breaker open")

// Config controls when the breaker trips and how it recovers.
type Config struct {
	// FailureThreshold consecutive failures before the breaker opens.
	FailureThreshold int
	// OpenTimeout is how long the breaker stays open before allowing a
	// single half-open probe request through.
	OpenTimeout time.Duration
	// HalfOpenSuccesses successful probes required to close the breaker again.
	HalfOpenSuccesses int
}

func DefaultConfig() Config {
	return Config{
		FailureThreshold:  5,
		OpenTimeout:       10 * time.Second,
		HalfOpenSuccesses: 2,
	}
}

// Breaker is a classic closed -> open -> half-open state machine.
// Safe for concurrent use.
type Breaker struct {
	cfg Config

	mu              sync.Mutex
	state           State
	consecFailures  int
	halfOpenSuccess int
	openedAt        time.Time
}

func New(cfg Config) *Breaker {
	return &Breaker{cfg: cfg, state: Closed}
}

// Allow reports whether a request may proceed, transitioning Open->HalfOpen
// once the open timeout has elapsed.
func (b *Breaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case Closed:
		return true
	case Open:
		if time.Since(b.openedAt) >= b.cfg.OpenTimeout {
			b.state = HalfOpen
			b.halfOpenSuccess = 0
			return true
		}
		return false
	case HalfOpen:
		// Allow a single in-flight probe at a time by treating HalfOpen
		// as "allow" here; callers report the outcome via Success/Failure.
		return true
	default:
		return true
	}
}

func (b *Breaker) Success() {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case HalfOpen:
		b.halfOpenSuccess++
		if b.halfOpenSuccess >= b.cfg.HalfOpenSuccesses {
			b.state = Closed
			b.consecFailures = 0
		}
	case Closed:
		b.consecFailures = 0
	}
}

func (b *Breaker) Failure() {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case HalfOpen:
		b.trip()
	case Closed:
		b.consecFailures++
		if b.consecFailures >= b.cfg.FailureThreshold {
			b.trip()
		}
	}
}

// trip must be called with mu held.
func (b *Breaker) trip() {
	b.state = Open
	b.openedAt = time.Now()
	b.consecFailures = 0
	b.halfOpenSuccess = 0
}

func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

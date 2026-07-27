package breaker

import (
	"testing"
	"time"
)

func TestBreaker_OpensAfterThreshold(t *testing.T) {
	b := New(Config{FailureThreshold: 3, OpenTimeout: time.Hour, HalfOpenSuccesses: 1})

	for i := 0; i < 2; i++ {
		if !b.Allow() {
			t.Fatalf("expected Allow() true before threshold reached")
		}
		b.Failure()
	}
	if b.State() != Closed {
		t.Fatalf("state = %v, want Closed before threshold", b.State())
	}

	b.Allow()
	b.Failure() // 3rd consecutive failure trips it

	if b.State() != Open {
		t.Fatalf("state = %v, want Open", b.State())
	}
	if b.Allow() {
		t.Fatalf("Allow() = true, want false while open")
	}
}

func TestBreaker_SuccessResetsFailureCount(t *testing.T) {
	b := New(Config{FailureThreshold: 3, OpenTimeout: time.Hour, HalfOpenSuccesses: 1})

	b.Failure()
	b.Failure()
	b.Success() // resets consecutive count
	b.Failure()
	b.Failure()

	if b.State() != Closed {
		t.Fatalf("state = %v, want Closed (failure count should have reset)", b.State())
	}
}

func TestBreaker_HalfOpenAfterTimeout(t *testing.T) {
	b := New(Config{FailureThreshold: 1, OpenTimeout: 10 * time.Millisecond, HalfOpenSuccesses: 1})

	b.Allow()
	b.Failure() // trips immediately (threshold=1)
	if b.State() != Open {
		t.Fatalf("state = %v, want Open", b.State())
	}

	time.Sleep(20 * time.Millisecond)

	if !b.Allow() {
		t.Fatalf("Allow() = false, want true after OpenTimeout elapsed")
	}
	if b.State() != HalfOpen {
		t.Fatalf("state = %v, want HalfOpen", b.State())
	}
}

func TestBreaker_HalfOpenClosesAfterEnoughSuccesses(t *testing.T) {
	b := New(Config{FailureThreshold: 1, OpenTimeout: time.Millisecond, HalfOpenSuccesses: 2})

	b.Allow()
	b.Failure()
	time.Sleep(5 * time.Millisecond)
	b.Allow() // transitions to HalfOpen

	b.Success()
	if b.State() != HalfOpen {
		t.Fatalf("state = %v, want still HalfOpen after 1 of 2 successes", b.State())
	}
	b.Success()
	if b.State() != Closed {
		t.Fatalf("state = %v, want Closed after enough half-open successes", b.State())
	}
}

func TestBreaker_HalfOpenFailureReopens(t *testing.T) {
	b := New(Config{FailureThreshold: 1, OpenTimeout: time.Millisecond, HalfOpenSuccesses: 2})

	b.Allow()
	b.Failure()
	time.Sleep(5 * time.Millisecond)
	b.Allow() // -> HalfOpen

	b.Failure()
	if b.State() != Open {
		t.Fatalf("state = %v, want Open after half-open probe failed", b.State())
	}
}

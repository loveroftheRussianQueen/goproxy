package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loveroftheRussianQueen/goproxy/internal/backend"
	"github.com/loveroftheRussianQueen/goproxy/internal/balancer"
	"github.com/loveroftheRussianQueen/goproxy/internal/breaker"
)

func newTestBackend(t *testing.T, srv *httptest.Server, weight int) *backend.Backend {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	b, err := backend.New(u.String(), weight)
	if err != nil {
		t.Fatalf("backend.New: %v", err)
	}
	return b
}

func TestProxy_RoutesToHealthyBackend(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	}))
	defer upstream.Close()

	b := newTestBackend(t, upstream, 1)
	pool := NewPool([]*backend.Backend{b}, balancer.NewRoundRobin(), breaker.DefaultConfig())
	p := New(pool, 2)

	req := httptest.NewRequest(http.MethodGet, "/anything", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Body.String(); got != "ok" {
		t.Fatalf("body = %q, want %q", got, "ok")
	}
}

func TestProxy_RetriesFailingBackend(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()

	var goodHits int32
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&goodHits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer good.Close()

	bFail := newTestBackend(t, failing, 1)
	bGood := newTestBackend(t, good, 1)

	pool := NewPool([]*backend.Backend{bFail, bGood}, balancer.NewRoundRobin(), breaker.DefaultConfig())
	p := New(pool, 2) // enough retries to try both backends

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (should have retried onto the good backend)", rec.Code)
	}
	if atomic.LoadInt32(&goodHits) == 0 {
		t.Fatalf("good backend was never hit")
	}
}

func TestProxy_AllBackendsDown(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer dead.Close()

	b := newTestBackend(t, dead, 1)
	pool := NewPool([]*backend.Backend{b}, balancer.NewRoundRobin(), breaker.DefaultConfig())
	p := New(pool, 0) // no retries: single backend, single attempt

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 from the sole backend", rec.Code)
	}
}

func TestProxy_CircuitBreakerOpensAndSkipsBackend(t *testing.T) {
	var hits int32
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()

	var goodHits int32
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&goodHits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer good.Close()

	bFail := newTestBackend(t, failing, 1)
	bGood := newTestBackend(t, good, 1)

	brkCfg := breaker.Config{FailureThreshold: 1, OpenTimeout: time.Hour, HalfOpenSuccesses: 1}
	pool := NewPool([]*backend.Backend{bFail, bGood}, balancer.NewRoundRobin(), brkCfg)
	p := New(pool, 2)

	// First request trips the breaker on bFail (threshold=1) and should
	// still succeed by retrying onto bGood.
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want 200", rec.Code)
	}

	hitsAfterFirst := atomic.LoadInt32(&hits)

	// Second request: bFail's breaker should now be open, so it must be
	// skipped entirely (no new hit), and bGood serves it directly.
	req2 := httptest.NewRequest(http.MethodGet, "/y", nil)
	rec2 := httptest.NewRecorder()
	p.ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("second request status = %d, want 200", rec2.Code)
	}
	if atomic.LoadInt32(&hits) != hitsAfterFirst {
		t.Fatalf("failing backend was hit again while its breaker should be open")
	}
}

func TestProxy_PostBodyIsReplayedOnRetry(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()

	var receivedBody string
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		receivedBody = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer good.Close()

	bFail := newTestBackend(t, failing, 1)
	bGood := newTestBackend(t, good, 1)
	pool := NewPool([]*backend.Backend{bFail, bGood}, balancer.NewRoundRobin(), breaker.DefaultConfig())
	p := New(pool, 2)

	req := httptest.NewRequest(http.MethodPost, "/submit", strings.NewReader("hello=world"))
	rec := httptest.NewRecorder()
	p.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if receivedBody != "hello=world" {
		t.Fatalf("good backend received body %q, want %q", receivedBody, "hello=world")
	}
}

// Package proxy implements the HTTP reverse proxy: backend selection,
// circuit breaking and safe retries live in a custom http.RoundTripper so
// retries only ever happen before any byte of the response has been sent
// to the client.
package proxy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/loveroftheRussianQueen/goproxy/internal/backend"
	"github.com/loveroftheRussianQueen/goproxy/internal/balancer"
	"github.com/loveroftheRussianQueen/goproxy/internal/breaker"
	"github.com/loveroftheRussianQueen/goproxy/internal/metrics"
)

// maxBufferedBody caps how much of a request body we'll buffer in memory
// to support retrying it against a different backend. Larger bodies are
// proxied without retry support (first attempt only).
const maxBufferedBody = 4 << 20 // 4 MiB

// Pool holds the live backend set, the selection strategy and one circuit
// breaker per backend. It is safe for concurrent use, including replacing
// the backend list at runtime (hot reload).
type Pool struct {
	mu       sync.RWMutex
	backends []*backend.Backend
	strategy balancer.Balancer
	breakers map[*backend.Backend]*breaker.Breaker
	brkCfg   breaker.Config
}

func NewPool(backends []*backend.Backend, strategy balancer.Balancer, brkCfg breaker.Config) *Pool {
	p := &Pool{
		backends: backends,
		strategy: strategy,
		breakers: make(map[*backend.Backend]*breaker.Breaker, len(backends)),
		brkCfg:   brkCfg,
	}
	for _, b := range backends {
		p.breakers[b] = breaker.New(brkCfg)
	}
	return p
}

// Backends returns a snapshot of the current backend list.
func (p *Pool) Backends() []*backend.Backend {
	p.mu.RLock()
	defer p.mu.RUnlock()
	out := make([]*backend.Backend, len(p.backends))
	copy(out, p.backends)
	return out
}

// SetBackends atomically replaces the backend list, e.g. on config reload.
// New backends get a fresh breaker; backends no longer present are dropped.
func (p *Pool) SetBackends(backends []*backend.Backend) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.backends = backends
	fresh := make(map[*backend.Backend]*breaker.Breaker, len(backends))
	for _, b := range backends {
		fresh[b] = breaker.New(p.brkCfg)
	}
	p.breakers = fresh
}

func (p *Pool) breakerFor(b *backend.Backend) *breaker.Breaker {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.breakers[b]
}

// pick returns the next backend to try, excluding anything already in tried.
func (p *Pool) pick(tried map[*backend.Backend]bool) *backend.Backend {
	p.mu.RLock()
	candidates := make([]*backend.Backend, 0, len(p.backends))
	for _, b := range p.backends {
		if !tried[b] {
			candidates = append(candidates, b)
		}
	}
	strategy := p.strategy
	p.mu.RUnlock()

	return strategy.Next(candidates)
}

// Proxy is an HTTP handler that load-balances requests across a Pool.
type Proxy struct {
	pool       *Pool
	maxRetries int
	rp         *httputil.ReverseProxy
}

func New(pool *Pool, maxRetries int) *Proxy {
	p := &Proxy{pool: pool, maxRetries: maxRetries}
	p.rp = &httputil.ReverseProxy{
		Director: func(*http.Request) {}, // backend chosen dynamically in the transport
		Transport: &retryTransport{
			pool:       pool,
			base:       http.DefaultTransport,
			maxRetries: maxRetries,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.Error("proxy: all backends failed", "path", r.URL.Path, "error", err)
			http.Error(w, "bad gateway", http.StatusBadGateway)
		},
	}
	return p
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.rp.ServeHTTP(w, r)
}

type retryTransport struct {
	pool       *Pool
	base       http.RoundTripper
	maxRetries int
}

func (t *retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	bodyBytes, retryable, err := bufferBody(req)
	if err != nil {
		return nil, err
	}

	tried := make(map[*backend.Backend]bool, t.maxRetries+1)
	var lastErr error

	maxAttempts := t.maxRetries + 1
	if !retryable {
		maxAttempts = 1
	}

	for attempt := 0; attempt < maxAttempts; attempt++ {
		b := t.pool.pick(tried)
		if b == nil {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, errors.New("no healthy backend available")
		}
		tried[b] = true

		br := t.pool.breakerFor(b)
		if br != nil && !br.Allow() {
			metrics.RetriesTotal.WithLabelValues("breaker_open").Inc()
			lastErr = fmt.Errorf("backend %s: %w", b, breaker.ErrOpen)
			continue
		}

		outReq := cloneForBackend(req, b, bodyBytes)

		b.IncConns()
		metrics.BackendActiveConns.WithLabelValues(b.String()).Set(float64(b.ActiveConns()))
		start := time.Now()
		resp, err := t.base.RoundTrip(outReq)
		b.DecConns()
		metrics.BackendActiveConns.WithLabelValues(b.String()).Set(float64(b.ActiveConns()))
		metrics.RequestDuration.WithLabelValues(b.String()).Observe(time.Since(start).Seconds())

		if err != nil {
			if br != nil {
				br.Failure()
			}
			metrics.RequestsTotal.WithLabelValues(b.String(), "transport_error").Inc()
			metrics.RetriesTotal.WithLabelValues("transport_error").Inc()
			lastErr = err
			continue
		}

		isLastAttempt := attempt == maxAttempts-1
		if resp.StatusCode >= 500 && !isLastAttempt {
			if br != nil {
				br.Failure()
			}
			metrics.RequestsTotal.WithLabelValues(b.String(), strconv.Itoa(resp.StatusCode)).Inc()
			metrics.RetriesTotal.WithLabelValues("5xx").Inc()
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			lastErr = fmt.Errorf("backend %s returned %d", b, resp.StatusCode)
			continue
		}

		if br != nil {
			if resp.StatusCode >= 500 {
				br.Failure()
			} else {
				br.Success()
			}
		}
		metrics.RequestsTotal.WithLabelValues(b.String(), strconv.Itoa(resp.StatusCode)).Inc()
		return resp, nil
	}

	return nil, lastErr
}

// bufferBody reads a bounded amount of the request body into memory so it
// can be replayed against multiple backends. Requests with no body are
// always "retryable" (nil bytes); bodies larger than maxBufferedBody are
// proxied as a single unbuffered attempt (retryable=false).
func bufferBody(req *http.Request) (body []byte, retryable bool, err error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, true, nil
	}
	limited := io.LimitReader(req.Body, maxBufferedBody+1)
	data, err := io.ReadAll(limited)
	req.Body.Close()
	if err != nil {
		return nil, false, err
	}
	if len(data) > maxBufferedBody {
		return data, false, nil
	}
	return data, true, nil
}

func cloneForBackend(req *http.Request, b *backend.Backend, body []byte) *http.Request {
	out := req.Clone(req.Context())
	out.URL.Scheme = b.URL.Scheme
	out.URL.Host = b.URL.Host
	out.URL.Path = joinPath(b.URL.Path, req.URL.Path)
	out.Host = b.URL.Host

	if req.Body != nil && req.Body != http.NoBody {
		out.Body = io.NopCloser(bytes.NewReader(body))
		out.ContentLength = int64(len(body))
		out.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(body)), nil
		}
	}
	return out
}

func joinPath(a, b string) string {
	if a == "" {
		return b
	}
	aSlash := strings.HasSuffix(a, "/")
	bSlash := strings.HasPrefix(b, "/")
	switch {
	case aSlash && bSlash:
		return a + b[1:]
	case !aSlash && !bSlash:
		return a + "/" + b
	default:
		return a + b
	}
}

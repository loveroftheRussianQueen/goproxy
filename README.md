# goproxy

An L7 HTTP reverse proxy / load balancer written in Go, with health checking,
per-backend circuit breaking, safe request retries, hot config reload and
Prometheus metrics.

## Features

- **Load balancing strategies**: round-robin, smooth weighted round-robin
  (nginx-style), least-connections.
- **Active health checks**: periodic HTTP probes flip backends alive/dead
  without needing a restart.
- **Circuit breaker per backend**: closed → open → half-open, so a failing
  upstream stops receiving traffic instead of being hammered with retries.
- **Retry-safe transport**: retries only ever happen before any byte of the
  response has reached the client. Request bodies up to 4 MiB are buffered
  so POST/PUT requests can be safely replayed against a different backend.
- **Hot reload**: `SIGHUP` reloads the backend list from disk without
  dropping in-flight connections or restarting the process.
- **Prometheus metrics** at `/metrics` on a separate port: request counts,
  latency histograms, active connections, backend health, breaker state,
  retry counts.
- **Graceful shutdown** on `SIGINT`/`SIGTERM`.

## Quick start

```bash
cp config.example.yaml config.yaml
# edit config.yaml with your backend URLs

go build -o bin/goproxy ./cmd/goproxy
./bin/goproxy -config config.yaml
```

Or with make:

```bash
make run
```

Reload backends without restarting (Unix):

```bash
kill -HUP $(pgrep goproxy)
```

## Architecture

```
cmd/goproxy/          entry point: config load, wiring, graceful shutdown
internal/
  backend/            Backend: URL, weight, atomic alive/conn-count state
  balancer/            Balancer strategies (round-robin, weighted, least-conn)
  breaker/             Per-backend circuit breaker state machine
  healthcheck/         Active HTTP health prober
  proxy/               ReverseProxy + retryTransport (selection, retry, breaker)
  config/              YAML config loading
  metrics/              Prometheus collectors
```

Request flow: `Proxy.ServeHTTP` delegates to a single `httputil.ReverseProxy`
whose `Transport` is a custom `retryTransport`. On each `RoundTrip`, it asks
the `Pool` for the next backend (via the configured balancer, skipping
backends already tried this request), checks that backend's circuit
breaker, and only calls the real `http.Transport` if allowed. Because
`httputil.ReverseProxy` doesn't write anything to the client until
`RoundTrip` returns, every retry in this loop is safe — nothing has been
sent yet.

## Testing

```bash
go test ./...
```

Covers: balancer selection/fairness (including a concurrent-use check),
the circuit breaker's full state machine, and end-to-end proxy behavior
against real `httptest` backends — routing, retry-on-5xx, retry-on-transport-error,
breaker trip + skip, and POST body replay across retries.

`-race` requires cgo (a C toolchain); CI runs it on Linux.

## Config reference

See [`config.example.yaml`](config.example.yaml) for all fields:
listen/metrics addresses, balancing `strategy`, `max_retries`, per-backend
`url`/`weight`, health check `path`/`interval`/`timeout`, and circuit
breaker `failure_threshold`/`open_timeout`/`half_open_successes`.

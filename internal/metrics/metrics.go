// Package metrics exposes Prometheus instrumentation for the proxy.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	RequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "goproxy",
		Name:      "requests_total",
		Help:      "Total proxied requests by backend and outcome status.",
	}, []string{"backend", "status"})

	RequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "goproxy",
		Name:      "request_duration_seconds",
		Help:      "Latency of proxied requests by backend.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"backend"})

	BackendUp = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "goproxy",
		Name:      "backend_up",
		Help:      "1 if the backend is currently considered alive, else 0.",
	}, []string{"backend"})

	BackendActiveConns = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "goproxy",
		Name:      "backend_active_connections",
		Help:      "In-flight requests currently routed to the backend.",
	}, []string{"backend"})

	CircuitBreakerState = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "goproxy",
		Name:      "circuit_breaker_state",
		Help:      "Circuit breaker state per backend: 0=closed 1=half_open 2=open.",
	}, []string{"backend"})

	RetriesTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "goproxy",
		Name:      "retries_total",
		Help:      "Total request retries against a different backend.",
	}, []string{"reason"})
)

func SetBackendUp(backendLabel string, alive bool) {
	v := 0.0
	if alive {
		v = 1.0
	}
	BackendUp.WithLabelValues(backendLabel).Set(v)
}

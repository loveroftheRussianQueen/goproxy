// Command goproxy runs an L7 reverse proxy / load balancer.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/loveroftheRussianQueen/goproxy/internal/backend"
	"github.com/loveroftheRussianQueen/goproxy/internal/balancer"
	"github.com/loveroftheRussianQueen/goproxy/internal/breaker"
	"github.com/loveroftheRussianQueen/goproxy/internal/config"
	"github.com/loveroftheRussianQueen/goproxy/internal/healthcheck"
	"github.com/loveroftheRussianQueen/goproxy/internal/metrics"
	"github.com/loveroftheRussianQueen/goproxy/internal/proxy"
)

func main() {
	configPath := flag.String("config", "config.yaml", "path to config file")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg, err := config.Load(*configPath)
	if err != nil {
		slog.Error("failed to load config", "error", err)
		os.Exit(1)
	}

	brkCfg := breaker.Config{
		FailureThreshold:  cfg.CircuitBreaker.FailureThreshold,
		OpenTimeout:       cfg.CircuitBreaker.OpenTimeout,
		HalfOpenSuccesses: cfg.CircuitBreaker.HalfOpenSuccesses,
	}

	backends, err := buildBackends(cfg.Backends)
	if err != nil {
		slog.Error("failed to build backends", "error", err)
		os.Exit(1)
	}

	pool := proxy.NewPool(backends, strategyFor(cfg.Strategy), brkCfg)
	p := proxy.New(pool, cfg.MaxRetries)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	checker := healthcheck.New(healthcheck.Config{
		Path:     cfg.HealthCheck.Path,
		Interval: cfg.HealthCheck.Interval,
		Timeout:  cfg.HealthCheck.Timeout,
	}, func(b *backend.Backend, alive bool) {
		metrics.SetBackendUp(b.String(), alive)
	})
	go checker.Run(ctx, pool.Backends)

	watchReload(ctx, *configPath, pool, brkCfg)

	proxySrv := &http.Server{Addr: cfg.ListenAddr, Handler: p}
	metricsSrv := &http.Server{Addr: cfg.MetricsAddr, Handler: metricsMux()}

	errCh := make(chan error, 2)
	go func() {
		slog.Info("proxy listening", "addr", cfg.ListenAddr)
		if err := proxySrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	go func() {
		slog.Info("metrics listening", "addr", cfg.MetricsAddr)
		if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	case err := <-errCh:
		slog.Error("server error", "error", err)
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = proxySrv.Shutdown(shutdownCtx)
	_ = metricsSrv.Shutdown(shutdownCtx)
	slog.Info("shutdown complete")
}

func metricsMux() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	return mux
}

func buildBackends(cfgs []config.BackendConfig) ([]*backend.Backend, error) {
	backends := make([]*backend.Backend, 0, len(cfgs))
	for _, c := range cfgs {
		b, err := backend.New(c.URL, c.Weight)
		if err != nil {
			return nil, err
		}
		backends = append(backends, b)
	}
	return backends, nil
}

func strategyFor(name string) balancer.Balancer {
	switch name {
	case "weighted":
		return balancer.NewWeightedRoundRobin()
	case "least_conn":
		return balancer.NewLeastConnections()
	default:
		return balancer.NewRoundRobin()
	}
}

// watchReload reloads the backend list from configPath on SIGHUP, without
// restarting the process or dropping in-flight connections.
func watchReload(ctx context.Context, configPath string, pool *proxy.Pool, brkCfg breaker.Config) {
	sighup := make(chan os.Signal, 1)
	signal.Notify(sighup, syscall.SIGHUP)

	go func() {
		for {
			select {
			case <-ctx.Done():
				signal.Stop(sighup)
				return
			case <-sighup:
				cfg, err := config.Load(configPath)
				if err != nil {
					slog.Error("config reload failed", "error", err)
					continue
				}
				backends, err := buildBackends(cfg.Backends)
				if err != nil {
					slog.Error("config reload failed", "error", err)
					continue
				}
				pool.SetBackends(backends)
				slog.Info("config reloaded", "backends", len(backends))
			}
		}
	}()
}

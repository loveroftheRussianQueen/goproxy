// Package healthcheck actively probes backends and updates their liveness.
package healthcheck

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/loveroftheRussianQueen/goproxy/internal/backend"
)

type Config struct {
	Path     string
	Interval time.Duration
	Timeout  time.Duration
}

func DefaultConfig() Config {
	return Config{
		Path:     "/health",
		Interval: 5 * time.Second,
		Timeout:  2 * time.Second,
	}
}

// OnChange is invoked whenever a backend's liveness flips, useful for metrics.
type OnChange func(b *backend.Backend, alive bool)

type Checker struct {
	cfg      Config
	client   *http.Client
	onChange OnChange
}

func New(cfg Config, onChange OnChange) *Checker {
	return &Checker{
		cfg:      cfg,
		client:   &http.Client{Timeout: cfg.Timeout},
		onChange: onChange,
	}
}

// Run blocks, probing whatever backends() currently returns on cfg.Interval
// until ctx is cancelled. Reading the backend list via a function (rather
// than a fixed slice) lets hot config reloads take effect without
// restarting the checker.
func (c *Checker) Run(ctx context.Context, backends func() []*backend.Backend) {
	ticker := time.NewTicker(c.cfg.Interval)
	defer ticker.Stop()

	c.probeAll(ctx, backends())
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.probeAll(ctx, backends())
		}
	}
}

func (c *Checker) probeAll(ctx context.Context, backends []*backend.Backend) {
	for _, b := range backends {
		go c.probe(ctx, b)
	}
}

func (c *Checker) probe(ctx context.Context, b *backend.Backend) {
	reqCtx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	u := *b.URL
	u.Path = c.cfg.Path

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		c.setAlive(b, false)
		return
	}

	resp, err := c.client.Do(req)
	alive := err == nil && resp.StatusCode < 500
	if resp != nil {
		resp.Body.Close()
	}
	if err != nil {
		slog.Debug("health check failed", "backend", b.String(), "error", err)
	}
	c.setAlive(b, alive)
}

func (c *Checker) setAlive(b *backend.Backend, alive bool) {
	if b.IsAlive() == alive {
		return
	}
	b.SetAlive(alive)
	slog.Info("backend health changed", "backend", b.String(), "alive", alive)
	if c.onChange != nil {
		c.onChange(b, alive)
	}
}

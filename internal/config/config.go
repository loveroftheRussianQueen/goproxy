// Package config loads and hot-reloads goproxy's YAML configuration.
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type BackendConfig struct {
	URL    string `yaml:"url"`
	Weight int    `yaml:"weight"`
}

type HealthCheckConfig struct {
	Path     string        `yaml:"path"`
	Interval time.Duration `yaml:"interval"`
	Timeout  time.Duration `yaml:"timeout"`
}

type CircuitBreakerConfig struct {
	FailureThreshold  int           `yaml:"failure_threshold"`
	OpenTimeout       time.Duration `yaml:"open_timeout"`
	HalfOpenSuccesses int           `yaml:"half_open_successes"`
}

type Config struct {
	ListenAddr        string               `yaml:"listen_addr"`
	MetricsAddr       string               `yaml:"metrics_addr"`
	Strategy          string               `yaml:"strategy"` // round_robin | weighted | least_conn
	MaxRetries        int                  `yaml:"max_retries"`
	Backends          []BackendConfig      `yaml:"backends"`
	HealthCheck       HealthCheckConfig    `yaml:"health_check"`
	CircuitBreaker    CircuitBreakerConfig `yaml:"circuit_breaker"`
}

func defaults() Config {
	return Config{
		ListenAddr:  ":8080",
		MetricsAddr: ":9090",
		Strategy:    "round_robin",
		MaxRetries:  2,
		HealthCheck: HealthCheckConfig{
			Path:     "/health",
			Interval: 5 * time.Second,
			Timeout:  2 * time.Second,
		},
		CircuitBreaker: CircuitBreakerConfig{
			FailureThreshold:  5,
			OpenTimeout:       10 * time.Second,
			HalfOpenSuccesses: 2,
		},
	}
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	cfg := defaults()
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if len(cfg.Backends) == 0 {
		return nil, fmt.Errorf("config: at least one backend is required")
	}
	return &cfg, nil
}

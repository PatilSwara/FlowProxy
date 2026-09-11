package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type ServerConfig struct {
	ListenAddr      string        `yaml:"listen_addr"`
	ReadTimeout     time.Duration `yaml:"read_timeout"`
	IdleTimeout     time.Duration `yaml:"idle_timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

type ProxyConfig struct {
	RequestTimeout time.Duration `yaml:"request_timeout"`
}

type BackendConfig struct {
	URL string `yaml:"url"`
}

type RateLimitConfig struct {
	Enabled        bool          `yaml:"enabled"`
	Rate           float64       `yaml:"rate"`
	Burst          int           `yaml:"burst"`
	SweepInterval  time.Duration `yaml:"sweep_interval"`
	StaleThreshold time.Duration `yaml:"stale_threshold"`
}

type HealthCheckConfig struct {
	Enabled           bool          `yaml:"enabled"`
	Interval          time.Duration `yaml:"interval"`
	Timeout           time.Duration `yaml:"timeout"`
	Path              string        `yaml:"path"`
	FailureThreshold  int           `yaml:"failure_threshold"`
	RecoveryThreshold int           `yaml:"recovery_threshold"`
}

type LoggingConfig struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

type Config struct {
	Server      ServerConfig      `yaml:"server"`
	Proxy       ProxyConfig       `yaml:"proxy"`
	Backends    []BackendConfig   `yaml:"backends"`
	RateLimit   RateLimitConfig   `yaml:"rate_limit"`
	HealthCheck HealthCheckConfig `yaml:"health_check"`
	Logging     LoggingConfig     `yaml:"logging"`
}

// Load reads and parses a YAML configuration file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse yaml: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}

	return &cfg, nil
}

// Validate checks if the configuration is well-formed according to the rules.
func (c *Config) Validate() error {
	// Server validation
	if c.Server.ListenAddr == "" {
		return errors.New("server.listen_addr is required")
	}
	host, port, err := net.SplitHostPort(c.Server.ListenAddr)
	if err != nil {
		return fmt.Errorf("server.listen_addr is invalid: %w", err)
	}
	if port == "" {
		return fmt.Errorf("server.listen_addr must include a port")
	}
	_ = host // host can be empty, e.g., ":8080"

	if c.Server.ReadTimeout <= 0 {
		return errors.New("server.read_timeout must be > 0")
	}
	if c.Server.IdleTimeout <= 0 {
		return errors.New("server.idle_timeout must be > 0")
	}
	if c.Server.ShutdownTimeout <= 0 {
		return errors.New("server.shutdown_timeout must be > 0")
	}

	// Proxy validation
	if c.Proxy.RequestTimeout <= 0 {
		return errors.New("proxy.request_timeout must be > 0")
	}

	// Backends validation
	if len(c.Backends) == 0 {
		return errors.New("at least one backend must be configured")
	}

	seenURLs := make(map[string]bool)
	var uniqueBackends []BackendConfig

	for _, b := range c.Backends {
		if b.URL == "" {
			return errors.New("backend url cannot be empty")
		}
		u, err := url.ParseRequestURI(b.URL)
		if err != nil {
			return fmt.Errorf("invalid backend url '%s': %w", b.URL, err)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return fmt.Errorf("backend url '%s' must have http or https scheme", b.URL)
		}

		canonicalURL := strings.ToLower(strings.TrimRight(b.URL, "/"))
		if seenURLs[canonicalURL] {
			// Skip duplicate
			continue
		}
		seenURLs[canonicalURL] = true
		uniqueBackends = append(uniqueBackends, b)
	}
	c.Backends = uniqueBackends // Deduplicate

	// Rate limit validation
	if c.RateLimit.Enabled {
		if c.RateLimit.Rate <= 0 {
			return errors.New("rate_limit.rate must be > 0")
		}
		if c.RateLimit.Burst <= 0 {
			return errors.New("rate_limit.burst must be > 0")
		}
		if c.RateLimit.SweepInterval <= 0 {
			return errors.New("rate_limit.sweep_interval must be > 0")
		}
		if c.RateLimit.StaleThreshold <= 0 {
			return errors.New("rate_limit.stale_threshold must be > 0")
		}
	}

	// Health check validation
	if c.HealthCheck.Enabled {
		if c.HealthCheck.Interval <= 0 {
			return errors.New("health_check.interval must be > 0")
		}
		if c.HealthCheck.Timeout <= 0 {
			return errors.New("health_check.timeout must be > 0")
		}
		if c.HealthCheck.Timeout >= c.HealthCheck.Interval {
			return errors.New("health_check.timeout must be < health_check.interval")
		}
		if c.HealthCheck.Path == "" {
			c.HealthCheck.Path = "/"
		}
		if !strings.HasPrefix(c.HealthCheck.Path, "/") {
			return errors.New("health_check.path must start with '/'")
		}
		if c.HealthCheck.FailureThreshold < 1 {
			return errors.New("health_check.failure_threshold must be >= 1")
		}
		if c.HealthCheck.RecoveryThreshold < 1 {
			return errors.New("health_check.recovery_threshold must be >= 1")
		}
	}

	// Logging validation
	c.Logging.Level = strings.ToLower(c.Logging.Level)
	if c.Logging.Level != "debug" && c.Logging.Level != "info" && c.Logging.Level != "warn" && c.Logging.Level != "error" {
		c.Logging.Level = "info" // default
	}

	c.Logging.Format = strings.ToLower(c.Logging.Format)
	if c.Logging.Format != "json" && c.Logging.Format != "text" {
		c.Logging.Format = "json" // default
	}

	return nil
}

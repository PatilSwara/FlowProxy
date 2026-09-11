package health

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"flowproxy/internal/config"
	"flowproxy/internal/pool"
)

// Checker periodically verifies the health of all backends in the pool.
type Checker struct {
	pool     *pool.Pool
	client   *http.Client
	interval time.Duration
	path     string
}

// New creates a new health checker.
func New(cfg *config.Config, p *pool.Pool) *Checker {
	return &Checker{
		pool: p,
		client: &http.Client{
			Timeout: cfg.HealthCheck.Timeout,
		},
		interval: cfg.HealthCheck.Interval,
		path:     cfg.HealthCheck.Path,
	}
}

// Start begins the periodic health checking loop in the background.
// It returns immediately and runs until the context is canceled.
func (c *Checker) Start(ctx context.Context) {
	ticker := time.NewTicker(c.interval)
	
	go func() {
		defer ticker.Stop()
		// Do an initial check immediately so we don't wait for the first tick
		c.checkAll(ctx)

		for {
			select {
			case <-ctx.Done():
				slog.Info("Health checker stopping")
				return
			case <-ticker.C:
				c.checkAll(ctx)
			}
		}
	}()
}

// checkAll concurrently checks all backends.
func (c *Checker) checkAll(ctx context.Context) {
	backends := c.pool.All()
	var wg sync.WaitGroup

	for _, b := range backends {
		wg.Add(1)
		go func(backendURL *url.URL) {
			defer wg.Done()
			c.checkOne(ctx, backendURL)
		}(b)
	}

	wg.Wait()
}

// checkOne performs an HTTP GET to the backend's health endpoint.
func (c *Checker) checkOne(ctx context.Context, backendURL *url.URL) {
	targetURL := backendURL.JoinPath(c.path)

	if ctx.Err() != nil {
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL.String(), nil)
	if err != nil {
		slog.Error("failed to create health check request", "url", targetURL.String(), "error", err)
		c.pool.RecordCheckResult(backendURL, false)
		return
	}

	resp, err := c.client.Do(req)
	if err != nil {
		slog.Debug("health check failed", "url", targetURL.String(), "error", err)
		c.pool.RecordCheckResult(backendURL, false)
		return
	}
	defer func() {
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		c.pool.RecordCheckResult(backendURL, true)
	} else {
		slog.Debug("health check bad status", "url", targetURL.String(), "status", resp.StatusCode)
		c.pool.RecordCheckResult(backendURL, false)
	}
}

package testutil

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flowproxy/internal/config"
	"flowproxy/internal/metrics"
	"flowproxy/internal/pool"
	"flowproxy/internal/proxy"
	"flowproxy/internal/ratelimit"
)

func TestIntegration_ProxyE2E(t *testing.T) {
	b1 := NewHealthyBackend()
	defer b1.Close()
	b2 := NewHealthyBackend()
	defer b2.Close()

	cfg := &config.Config{
		Server: config.ServerConfig{
			ListenAddr: ":0",
		},
		Proxy: config.ProxyConfig{
			RequestTimeout: 2 * time.Second,
		},
		Backends: []config.BackendConfig{
			{URL: b1.URL},
			{URL: b2.URL},
		},
		RateLimit: config.RateLimitConfig{
			Enabled: true,
			Rate:    100,
			Burst:   100,
		},
	}

	p, _ := pool.New(cfg)
	limiter := ratelimit.NewManager(cfg)
	met := metrics.NewCollector()
	handler := proxy.NewProxyHandler(cfg, p, limiter, met)

	ts := httptest.NewServer(handler)
	defer ts.Close()

	// 1. Successful routing
	resp1, err := http.Get(ts.URL + "/test")
	if err != nil {
		t.Fatalf("failed to make request 1: %v", err)
	}
	defer resp1.Body.Close()

	resp2, err := http.Get(ts.URL + "/test")
	if err != nil {
		t.Fatalf("failed to make request 2: %v", err)
	}
	defer resp2.Body.Close()

	if resp1.StatusCode != http.StatusOK || resp2.StatusCode != http.StatusOK {
		t.Errorf("expected status 200")
	}

	// Read both bodies
	body1, _ := io.ReadAll(resp1.Body)
	body2, _ := io.ReadAll(resp2.Body)

	// In testutil, the NewHealthyBackend doesn't include the server's own port in the response
	// so we just verify metrics have 2 requests and they succeeded.
	if !strings.Contains(string(body1), "/test") || !strings.Contains(string(body2), "/test") {
		t.Errorf("expected response to contain /test")
	}

	// 2. Metrics check
	// The proxy records the final outcome as its handler returns.
	// Wait for server handlers to finish before reading the counters.
	ts.Close()
	snap := met.Snapshot()
	if snap["total_requests"] != 2 {
		t.Errorf("expected 2 total request in metrics, got %d", snap["total_requests"])
	}
	if snap["successes"] != 2 {
		t.Errorf("expected 2 success in metrics, got %d", snap["successes"])
	}
}

func TestIntegration_RateLimiter(t *testing.T) {
	b1 := NewHealthyBackend()
	defer b1.Close()

	cfg := &config.Config{
		Proxy: config.ProxyConfig{
			RequestTimeout: 2 * time.Second,
		},
		Backends: []config.BackendConfig{{URL: b1.URL}},
		RateLimit: config.RateLimitConfig{
			Enabled: true,
			Rate:    2,
			Burst:   2,
		},
	}

	p, _ := pool.New(cfg)
	limiter := ratelimit.NewManager(cfg)
	met := metrics.NewCollector()
	handler := proxy.NewProxyHandler(cfg, p, limiter, met)

	ts := httptest.NewServer(handler)
	defer ts.Close()

	// 1st request -> ok
	resp1, _ := http.Get(ts.URL)
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Errorf("expected 200 on 1st req, got %d", resp1.StatusCode)
	}

	// 2nd request -> ok
	resp2, _ := http.Get(ts.URL)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Errorf("expected 200 on 2nd req, got %d", resp2.StatusCode)
	}

	// 3rd request -> 429 Too Many Requests
	resp3, _ := http.Get(ts.URL)
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusTooManyRequests {
		t.Errorf("expected 429 on 3rd req, got %d", resp3.StatusCode)
	}

	if retry := resp3.Header.Get("Retry-After"); retry != "1" {
		t.Errorf("expected Retry-After 1, got %s", retry)
	}

	// Verify metrics for 429 fix
	// The proxy records the final outcome as its handler returns.
	// Wait for server handlers to finish before reading the counters.
	ts.Close()
	snap := met.Snapshot()
	if snap["successes"] != 2 {
		t.Errorf("expected 2 successes, got %d", snap["successes"])
	}
	if snap["failures"] != 1 {
		t.Errorf("expected 1 failure for the rate-limited request, got %d", snap["failures"])
	}
	if snap["rate_limited"] != 1 {
		t.Errorf("expected 1 rate_limited count, got %d", snap["rate_limited"])
	}
}

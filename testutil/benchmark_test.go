package testutil

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"flowproxy/internal/config"
	"flowproxy/internal/metrics"
	"flowproxy/internal/pool"
	"flowproxy/internal/proxy"
	"flowproxy/internal/ratelimit"
)

func BenchmarkProxyHandler_ServeHTTP(b *testing.B) {
	backend := NewHealthyBackend()
	defer backend.Close()

	cfg := &config.Config{
		Proxy: config.ProxyConfig{
			RequestTimeout: 2 * time.Second,
		},
		Backends: []config.BackendConfig{
			{URL: backend.URL},
		},
		RateLimit: config.RateLimitConfig{
			Enabled: false,
		},
	}

	p, _ := pool.New(cfg)
	met := metrics.NewCollector()
	handler := proxy.NewProxyHandler(cfg, p, nil, met)

	// Create a single recorder to reuse or allocate minimally inside the loop
	// For accurate proxy benchmarking, we must record per request
	b.ResetTimer()
	b.ReportAllocs()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Result().StatusCode != http.StatusOK {
				b.Error("expected 200 OK")
			}
		}
	})
}

func BenchmarkProxyHandler_WithRateLimit(b *testing.B) {
	backend := NewHealthyBackend()
	defer backend.Close()

	cfg := &config.Config{
		Proxy: config.ProxyConfig{
			RequestTimeout: 2 * time.Second,
		},
		Backends: []config.BackendConfig{
			{URL: backend.URL},
		},
		RateLimit: config.RateLimitConfig{
			Enabled: true,
			Rate:    1000000, // High rate to prevent blocking
			Burst:   1000000,
		},
	}

	p, _ := pool.New(cfg)
	limiter := ratelimit.NewManager(cfg)
	met := metrics.NewCollector()
	handler := proxy.NewProxyHandler(cfg, p, limiter, met)

	req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
	req.RemoteAddr = "192.168.1.100:54321"

	b.ResetTimer()
	b.ReportAllocs()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			req := httptest.NewRequest(http.MethodGet, "http://localhost:8080/", nil)
			req.RemoteAddr = "192.168.1.100:54321"
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusOK {
				b.Errorf("rate-limited benchmark returned %d", rr.Code)
			}
		}
	})
}

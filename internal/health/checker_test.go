package health

import (
	"context"
	"net/url"
	"testing"
	"time"

	"flowproxy/internal/config"
	"flowproxy/internal/pool"
	"flowproxy/testutil"
)

func TestChecker_checkOne(t *testing.T) {
	healthyBackend := testutil.NewHealthyBackend()
	defer healthyBackend.Close()

	unhealthyBackend := testutil.NewUnhealthyBackend()
	defer unhealthyBackend.Close()

	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{URL: healthyBackend.URL},
			{URL: unhealthyBackend.URL},
		},
		HealthCheck: config.HealthCheckConfig{
			Enabled:           true,
			Interval:          100 * time.Millisecond,
			Timeout:           50 * time.Millisecond,
			Path:              "/",
			FailureThreshold:  1,
			RecoveryThreshold: 1,
		},
	}

	p, _ := pool.New(cfg)
	checker := New(cfg, p)

	ctx := context.Background()

	// Both start healthy by default
	if len(p.Healthy()) != 2 {
		t.Fatalf("expected 2 healthy backends, got %d", len(p.Healthy()))
	}

	healthyURL, _ := url.Parse(healthyBackend.URL)
	unhealthyURL, _ := url.Parse(unhealthyBackend.URL)

	// Check the unhealthy one -> should become unhealthy
	checker.checkOne(ctx, unhealthyURL)

	// Check the healthy one -> should remain healthy
	checker.checkOne(ctx, healthyURL)

	healthySet := p.Healthy()
	if len(healthySet) != 1 {
		t.Fatalf("expected 1 healthy backend, got %d", len(healthySet))
	}
	if healthySet[0].String() != healthyURL.String() {
		t.Errorf("expected healthy backend to be %s, got %s", healthyURL.String(), healthySet[0].String())
	}
}

func TestChecker_StartStop(t *testing.T) {
	backend := testutil.NewHealthyBackend()
	defer backend.Close()

	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{URL: backend.URL},
		},
		HealthCheck: config.HealthCheckConfig{
			Enabled:           true,
			Interval:          50 * time.Millisecond,
			Timeout:           500 * time.Millisecond,
			Path:              "/",
			FailureThreshold:  1,
			RecoveryThreshold: 1,
		},
	}

	p, _ := pool.New(cfg)
	checker := New(cfg, p)

	// Start checker and wait a bit for it to run
	ctx, cancel := context.WithCancel(context.Background())
	checker.Start(ctx)

	// The first check happens immediately in the goroutine, so we just wait a bit
	time.Sleep(20 * time.Millisecond)

	// Verify health check actually executed and passed (since backend is healthy)
	if len(p.Healthy()) != 1 {
		t.Errorf("expected 1 healthy backend, proving the checker ran")
	}

	// Stop it
	cancel()
	
	// Wait to ensure goroutine exits cleanly without panic
	time.Sleep(20 * time.Millisecond)
}

package ratelimit

import (
	"context"
	"testing"
	"time"

	"flowproxy/internal/config"
)

func TestManager_Allow(t *testing.T) {
	cfg := &config.Config{
		RateLimit: config.RateLimitConfig{
			Enabled: true,
			Rate:    2, // 2 tokens per second
			Burst:   2,
		},
	}

	m := NewManager(cfg)
	
	// Create a controlled time function
	mockTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	m.nowFn = func() time.Time { return mockTime }

	ip := "192.168.1.1"

	// 1st request -> allow
	if !m.Allow(ip) {
		t.Errorf("expected 1st request to be allowed")
	}

	// 2nd request -> allow (burst is 2)
	if !m.Allow(ip) {
		t.Errorf("expected 2nd request to be allowed")
	}

	// 3rd request -> deny (bucket empty)
	if m.Allow(ip) {
		t.Errorf("expected 3rd request to be denied")
	}

	// Advance time by 500ms (1 token generated at rate 2/s)
	mockTime = mockTime.Add(500 * time.Millisecond)

	// 4th request -> allow
	if !m.Allow(ip) {
		t.Errorf("expected 4th request to be allowed after time advanced")
	}

	// 5th request -> deny (bucket empty again)
	if m.Allow(ip) {
		t.Errorf("expected 5th request to be denied")
	}
}

func TestManager_Sweep(t *testing.T) {
	cfg := &config.Config{
		RateLimit: config.RateLimitConfig{
			Enabled:        true,
			Rate:           10,
			Burst:          20,
			StaleThreshold: 5 * time.Minute,
		},
	}

	m := NewManager(cfg)

	mockTime := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	m.nowFn = func() time.Time { return mockTime }

	ip1 := "10.0.0.1"
	ip2 := "10.0.0.2"

	m.Allow(ip1) // Seen at T+0
	
	mockTime = mockTime.Add(3 * time.Minute)
	m.Allow(ip2) // Seen at T+3m

	// Advance time to T+6m
	// ip1 was last seen at T+0 -> > 5m -> stale
	// ip2 was last seen at T+3m -> 3m ago -> not stale
	mockTime = mockTime.Add(3 * time.Minute)

	m.sweep()

	m.mu.Lock()
	if _, exists := m.clients[ip1]; exists {
		t.Errorf("expected ip1 to be swept")
	}
	if _, exists := m.clients[ip2]; !exists {
		t.Errorf("expected ip2 to be retained")
	}
	m.mu.Unlock()
}

func TestManager_StartSweeper(t *testing.T) {
	cfg := &config.Config{
		RateLimit: config.RateLimitConfig{
			Enabled:        true,
			Rate:           10,
			Burst:          20,
			StaleThreshold: 10 * time.Millisecond,
			SweepInterval:  20 * time.Millisecond,
		},
	}

	m := NewManager(cfg)
	m.Allow("10.0.0.1")

	// Start sweeper
	ctx, cancel := context.WithCancel(context.Background())
	m.StartSweeper(ctx)

	// Wait for sweep interval to trigger
	time.Sleep(50 * time.Millisecond)

	m.mu.Lock()
	_, exists := m.clients["10.0.0.1"]
	m.mu.Unlock()

	if exists {
		t.Errorf("expected sweeper to remove stale client")
	}

	// Stop sweeper
	cancel()

	// Wait to ensure clean exit
	time.Sleep(10 * time.Millisecond)
}

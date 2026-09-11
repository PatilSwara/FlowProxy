package pool

import (
	"errors"
	"net/url"
	"sync"
	"testing"

	"flowproxy/internal/config"
)

func TestPool_Next_FixedSet_ExactDistribution(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{URL: "http://b1"},
			{URL: "http://b2"},
			{URL: "http://b3"},
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("failed to create pool: %v", err)
	}

	counts := make(map[string]int)
	for i := 0; i < 9; i++ {
		u, err := p.Next()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		counts[u.String()]++
	}

	for _, urlStr := range []string{"http://b1", "http://b2", "http://b3"} {
		if counts[urlStr] != 3 {
			t.Errorf("expected 3 requests to %s, got %d", urlStr, counts[urlStr])
		}
	}
}

func TestPool_Next_DynamicSet_ApproximateDistribution(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{URL: "http://b1"},
			{URL: "http://b2"},
			{URL: "http://b3"},
		},
		HealthCheck: config.HealthCheckConfig{
			Enabled:          true,
			FailureThreshold: 1,
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("failed to create pool: %v", err)
	}

	// 1st request
	_, _ = p.Next()

	// b2 goes down
	b2URL, _ := url.Parse("http://b2")
	p.RecordCheckResult(b2URL, false)

	// Next 8 requests
	counts := make(map[string]int)
	for i := 0; i < 8; i++ {
		u, err := p.Next()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		counts[u.String()]++
	}

	if counts["http://b2"] != 0 {
		t.Errorf("expected 0 requests to b2, got %d", counts["http://b2"])
	}

	// b1 and b3 should have roughly 4 each (acceptable if 3 and 5 due to modulo shift)
	diff := counts["http://b1"] - counts["http://b3"]
	if diff < -1 || diff > 1 {
		t.Errorf("expected roughly even distribution between b1 and b3, got %d and %d", counts["http://b1"], counts["http://b3"])
	}
}

func TestPool_Next_Concurrent(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{URL: "http://b1"},
			{URL: "http://b2"},
			{URL: "http://b3"},
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("failed to create pool: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				_, err := p.Next()
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
			}
		}()
	}
	wg.Wait()
}

func TestPool_RecordCheckResult_StateTransitions(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{URL: "http://b1"},
		},
		HealthCheck: config.HealthCheckConfig{
			Enabled:           true,
			FailureThreshold:  3,
			RecoveryThreshold: 2,
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("failed to create pool: %v", err)
	}

	b1URL, _ := url.Parse("http://b1")

	// Initially healthy
	if len(p.Healthy()) != 1 {
		t.Errorf("expected 1 healthy backend")
	}

	// 1st failure -> still healthy
	p.RecordCheckResult(b1URL, false)
	if len(p.Healthy()) != 1 {
		t.Errorf("expected 1 healthy backend after 1 failure")
	}

	// 2nd failure -> still healthy
	p.RecordCheckResult(b1URL, false)
	if len(p.Healthy()) != 1 {
		t.Errorf("expected 1 healthy backend after 2 failures")
	}

	// 3rd failure -> unhealthy
	p.RecordCheckResult(b1URL, false)
	if len(p.Healthy()) != 0 {
		t.Errorf("expected 0 healthy backends after 3 failures")
	}

	// 1st success -> still unhealthy
	p.RecordCheckResult(b1URL, true)
	if len(p.Healthy()) != 0 {
		t.Errorf("expected 0 healthy backends after 1 success")
	}

	// 2nd success -> healthy again
	p.RecordCheckResult(b1URL, true)
	if len(p.Healthy()) != 1 {
		t.Errorf("expected 1 healthy backend after 2 successes")
	}
}

func TestPool_RecordCheckResult_AntiFlapping(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{URL: "http://b1"},
		},
		HealthCheck: config.HealthCheckConfig{
			Enabled:           true,
			FailureThreshold:  3,
			RecoveryThreshold: 2,
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("failed to create pool: %v", err)
	}

	b1URL, _ := url.Parse("http://b1")

	// Alternating results should never trigger a state change
	for i := 0; i < 10; i++ {
		p.RecordCheckResult(b1URL, false)
		p.RecordCheckResult(b1URL, true)
		if len(p.Healthy()) != 1 {
			t.Fatalf("expected backend to stay healthy during flapping")
		}
	}
}

func TestPool_AllUnhealthy(t *testing.T) {
	cfg := &config.Config{
		Backends: []config.BackendConfig{
			{URL: "http://b1"},
		},
		HealthCheck: config.HealthCheckConfig{
			Enabled:          true,
			FailureThreshold: 1,
		},
	}

	p, err := New(cfg)
	if err != nil {
		t.Fatalf("failed to create pool: %v", err)
	}

	b1URL, _ := url.Parse("http://b1")
	p.RecordCheckResult(b1URL, false)

	_, err = p.Next()
	if !errors.Is(err, ErrNoHealthyBackend) {
		t.Errorf("expected ErrNoHealthyBackend, got %v", err)
	}
}

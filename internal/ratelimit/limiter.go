package ratelimit

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"flowproxy/internal/config"
)

// clientLimiter wraps a rate.Limiter with the last time it was seen.
type clientLimiter struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// Manager handles per-client rate limiting.
type Manager struct {
	mu             sync.Mutex
	clients        map[string]*clientLimiter
	rate           rate.Limit
	burst          int
	staleThreshold time.Duration
	sweepInterval  time.Duration
	nowFn          func() time.Time // Injectable for tests
}

// NewManager creates a new rate limit manager from config.
func NewManager(cfg *config.Config) *Manager {
	return &Manager{
		clients:        make(map[string]*clientLimiter),
		rate:           rate.Limit(cfg.RateLimit.Rate),
		burst:          cfg.RateLimit.Burst,
		staleThreshold: cfg.RateLimit.StaleThreshold,
		sweepInterval:  cfg.RateLimit.SweepInterval,
		nowFn:          time.Now,
	}
}

// Allow checks if the given clientIP is allowed to make a request.
// It returns true if allowed, false if rate limited.
func (m *Manager) Allow(clientIP string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn()
	v, exists := m.clients[clientIP]
	if !exists {
		v = &clientLimiter{
			limiter: rate.NewLimiter(m.rate, m.burst),
		}
		m.clients[clientIP] = v
	}

	v.lastSeen = now

	// rate.Limiter's Allow is thread-safe on its own, but we call it while holding the map lock
	// to avoid a TOCTOU race where the sweeper might delete the limiter between us
	// fetching it from the map and calling Allow on it. 
	// If performance becomes a bottleneck, the sweeper could mark limiters for deletion
	// rather than deleting them immediately, but a single lock is simpler and correct for now.
	// Since we use the injected nowFn for tests, we use AllowN to pass the time.
	return v.limiter.AllowN(now, 1)
}

// StartSweeper starts a background goroutine to clean up stale rate limiters.
func (m *Manager) StartSweeper(ctx context.Context) {
	ticker := time.NewTicker(m.sweepInterval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				slog.Info("Rate limiter sweeper stopping")
				return
			case <-ticker.C:
				m.sweep()
			}
		}
	}()
}

// sweep removes limiters that haven't been seen recently.
func (m *Manager) sweep() {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := m.nowFn()
	swept := 0
	for ip, v := range m.clients {
		if now.Sub(v.lastSeen) > m.staleThreshold {
			delete(m.clients, ip)
			swept++
		}
	}

	if swept > 0 {
		slog.Debug("Swept stale rate limiters", "count", swept)
	}
}

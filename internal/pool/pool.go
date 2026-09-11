package pool

import (
	"errors"
	"net/url"
	"sync"
	"sync/atomic"

	"flowproxy/internal/config"
)

// ErrNoHealthyBackend is returned when no backend is available to serve the request.
var ErrNoHealthyBackend = errors.New("no healthy backend available")

// backend represents a single proxy destination.
// Mutable fields are unexported to prevent unsynchronized access.
type backend struct {
	URL             *url.URL
	healthy         bool
	consecFailures  int
	consecSuccesses int
}

// BackendStatus is an exported snapshot of a backend's state for metrics/admin.
type BackendStatus struct {
	URL     string `json:"url"`
	Healthy bool   `json:"healthy"`
}

// Pool manages a collection of backends and provides round-robin selection.
type Pool struct {
	mu                sync.RWMutex
	backends          []*backend
	counter           atomic.Uint64
	failureThreshold  int
	recoveryThreshold int
}

// New creates a new backend pool from configuration.
func New(cfg *config.Config) (*Pool, error) {
	var backends []*backend
	for _, bCfg := range cfg.Backends {
		u, err := url.Parse(bCfg.URL)
		if err != nil {
			return nil, err
		}
		backends = append(backends, &backend{
			URL:     u,
			healthy: true, // All backends start as healthy
		})
	}

	p := &Pool{
		backends: backends,
	}

	if cfg.HealthCheck.Enabled {
		p.failureThreshold = cfg.HealthCheck.FailureThreshold
		p.recoveryThreshold = cfg.HealthCheck.RecoveryThreshold
	}

	return p, nil
}

// Healthy returns a slice of currently healthy backend URLs.
// It holds the read lock only long enough to copy the pointers.
func (p *Pool) Healthy() []*url.URL {
	p.mu.RLock()
	defer p.mu.RUnlock()

	healthy := make([]*url.URL, 0, len(p.backends))
	for _, b := range p.backends {
		if b.healthy {
			healthy = append(healthy, b.URL)
		}
	}
	return healthy
}

// All returns a slice of all configured backend URLs.
func (p *Pool) All() []*url.URL {
	p.mu.RLock()
	defer p.mu.RUnlock()

	all := make([]*url.URL, 0, len(p.backends))
	for _, b := range p.backends {
		all = append(all, b.URL)
	}
	return all
}

// Next selects the next healthy backend using approximate round-robin.
func (p *Pool) Next() (*url.URL, error) {
	healthy := p.Healthy()
	if len(healthy) == 0 {
		return nil, ErrNoHealthyBackend
	}

	idx := p.counter.Add(1)
	return healthy[idx%uint64(len(healthy))], nil
}

// RecordCheckResult records a health check outcome and manages state transitions.
func (p *Pool) RecordCheckResult(backendURL *url.URL, success bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, b := range p.backends {
		if b.URL.String() == backendURL.String() {
			if success {
				b.consecFailures = 0
				b.consecSuccesses++
				if !b.healthy && b.consecSuccesses >= p.recoveryThreshold {
					b.healthy = true
				}
			} else {
				b.consecSuccesses = 0
				b.consecFailures++
				if b.healthy && b.consecFailures >= p.failureThreshold {
					b.healthy = false
				}
			}
			break
		}
	}
}

// Snapshot returns a copy of the health state for all backends.
func (p *Pool) Snapshot() []BackendStatus {
	p.mu.RLock()
	defer p.mu.RUnlock()

	statuses := make([]BackendStatus, len(p.backends))
	for i, b := range p.backends {
		statuses[i] = BackendStatus{
			URL:     b.URL.String(),
			Healthy: b.healthy,
		}
	}
	return statuses
}

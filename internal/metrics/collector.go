package metrics

import (
	"sync/atomic"
	"time"
)

// Collector holds lock-free counters for application metrics.
type Collector struct {
	totalRequests  atomic.Int64
	activeRequests atomic.Int64
	successes      atomic.Int64
	failures       atomic.Int64
	rateLimited    atomic.Int64

	// Very simple fixed bucket histogram for request latency in milliseconds
	latUnder10ms  atomic.Int64
	latUnder50ms  atomic.Int64
	latUnder100ms atomic.Int64
	latUnder500ms atomic.Int64
	latUnder1s    atomic.Int64
	latOver1s     atomic.Int64
}

// NewCollector creates a new metrics collector.
func NewCollector() *Collector {
	return &Collector{}
}

// Snapshot returns the current metrics values.
func (c *Collector) Snapshot() map[string]int64 {
	return map[string]int64{
		"total_requests":     c.totalRequests.Load(),
		"active_requests":    c.activeRequests.Load(),
		"successes":          c.successes.Load(),
		"failures":           c.failures.Load(),
		"rate_limited":       c.rateLimited.Load(),
		"lat_under_10ms":     c.latUnder10ms.Load(),
		"lat_under_50ms":     c.latUnder50ms.Load(),
		"lat_under_100ms":    c.latUnder100ms.Load(),
		"lat_under_500ms":    c.latUnder500ms.Load(),
		"lat_under_1s":       c.latUnder1s.Load(),
		"lat_over_1s":        c.latOver1s.Load(),
	}
}

// RecordRequestStart increments total and active requests.
func (c *Collector) RecordRequestStart() {
	c.totalRequests.Add(1)
	c.activeRequests.Add(1)
}

// RecordRequestEnd decrements active requests and records status and latency.
func (c *Collector) RecordRequestEnd(duration time.Duration, success bool) {
	c.activeRequests.Add(-1)
	
	if success {
		c.successes.Add(1)
	} else {
		c.failures.Add(1)
	}

	ms := duration.Milliseconds()
	if ms < 10 {
		c.latUnder10ms.Add(1)
	} else if ms < 50 {
		c.latUnder50ms.Add(1)
	} else if ms < 100 {
		c.latUnder100ms.Add(1)
	} else if ms < 500 {
		c.latUnder500ms.Add(1)
	} else if ms < 1000 {
		c.latUnder1s.Add(1)
	} else {
		c.latOver1s.Add(1)
	}
}

// RecordRateLimited increments the rate limited counter.
func (c *Collector) RecordRateLimited() {
	c.rateLimited.Add(1)
}

package metrics

import (
	"sync"
	"testing"
	"time"
)

func TestCollector_RecordRequestEnd(t *testing.T) {
	c := NewCollector()

	c.RecordRequestStart()
	c.RecordRequestEnd(5*time.Millisecond, true)

	c.RecordRequestStart()
	c.RecordRequestEnd(55*time.Millisecond, false)

	snap := c.Snapshot()
	if snap["total_requests"] != 2 {
		t.Errorf("expected 2 total requests, got %d", snap["total_requests"])
	}
	if snap["active_requests"] != 0 {
		t.Errorf("expected 0 active requests, got %d", snap["active_requests"])
	}
	if snap["successes"] != 1 {
		t.Errorf("expected 1 success, got %d", snap["successes"])
	}
	if snap["failures"] != 1 {
		t.Errorf("expected 1 failure, got %d", snap["failures"])
	}
	if snap["lat_under_10ms"] != 1 {
		t.Errorf("expected 1 request under 10ms, got %d", snap["lat_under_10ms"])
	}
	if snap["lat_under_100ms"] != 1 {
		t.Errorf("expected 1 request under 100ms, got %d", snap["lat_under_100ms"])
	}
}

func TestCollector_Concurrent(t *testing.T) {
	c := NewCollector()
	var wg sync.WaitGroup

	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				c.RecordRequestStart()
				time.Sleep(time.Microsecond)
				c.RecordRequestEnd(20*time.Millisecond, true)
			}
		}()
	}

	wg.Wait()

	snap := c.Snapshot()
	if snap["total_requests"] != 10000 {
		t.Errorf("expected 10000 total requests, got %d", snap["total_requests"])
	}
	if snap["active_requests"] != 0 {
		t.Errorf("expected 0 active requests, got %d", snap["active_requests"])
	}
	if snap["successes"] != 10000 {
		t.Errorf("expected 10000 successes, got %d", snap["successes"])
	}
	if snap["lat_under_50ms"] != 10000 {
		t.Errorf("expected 10000 requests under 50ms, got %d", snap["lat_under_50ms"])
	}
}

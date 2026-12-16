package testutil

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	"flowproxy/internal/config"
	"flowproxy/internal/metrics"
	"flowproxy/internal/pool"
	"flowproxy/internal/proxy"
)

type listenerRun struct {
	Route            string
	Workers          int
	Repeat           int
	Go               string
	SuccessfulPerSec float64
	P95Millis        float64
	StatusCounts     map[int]int
}

func measureListener(t *testing.T, url string, workers int, duration time.Duration) listenerRun {
	t.Helper()
	transport := &http.Transport{MaxIdleConnsPerHost: workers}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	request := func() int {
		res, err := client.Get(url)
		if err != nil {
			return 0
		}
		defer res.Body.Close()
		if _, err := io.Copy(io.Discard, res.Body); err != nil {
			return 0
		}
		return res.StatusCode
	}

	type workerResult struct {
		latencies    []time.Duration
		statuses     map[int]int
		warmupErrors int
	}
	perWorker := make([]workerResult, workers)
	var ready, done sync.WaitGroup
	ready.Add(workers)
	done.Add(workers)
	start := make(chan struct{})
	var deadline time.Time
	for i := range perWorker {
		go func() {
			defer done.Done()
			sample := workerResult{statuses: make(map[int]int)}
			for range 10 {
				if request() != http.StatusOK {
					sample.warmupErrors++
				}
			}
			ready.Done()
			<-start
			for time.Now().Before(deadline) {
				begin := time.Now()
				status := request()
				elapsed := time.Since(begin)
				sample.statuses[status]++
				if status == http.StatusOK {
					sample.latencies = append(sample.latencies, elapsed)
				}
			}
			perWorker[i] = sample
		}()
	}
	ready.Wait()
	begin := time.Now()
	deadline = begin.Add(duration)
	close(start)
	done.Wait()
	seconds := time.Since(begin).Seconds()
	run := listenerRun{Workers: workers, Go: runtime.Version(), StatusCounts: make(map[int]int)}
	var latencies []time.Duration
	for _, worker := range perWorker {
		if worker.warmupErrors != 0 {
			t.Fatalf("warm-up had %d unsuccessful requests", worker.warmupErrors)
		}
		latencies = append(latencies, worker.latencies...)
		for status, count := range worker.statuses {
			run.StatusCounts[status] += count
		}
	}
	if len(latencies) == 0 {
		t.Fatal("listener returned zero successful responses")
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	run.P95Millis = float64(latencies[(95*len(latencies)+99)/100-1]) / float64(time.Millisecond)
	run.SuccessfulPerSec = float64(len(latencies)) / seconds
	return run
}

func TestListenerExperiment(t *testing.T) {
	path := os.Getenv("FLOWPROXY_LISTENER_RESULTS")
	if path == "" {
		t.Skip("opt-in local listener experiment")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	payload := bytes.Repeat([]byte("x"), 1024)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer backend.Close()
	cfg := &config.Config{
		Proxy:    config.ProxyConfig{RequestTimeout: 2 * time.Second},
		Backends: []config.BackendConfig{{URL: backend.URL}},
	}
	p, err := pool.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(proxy.NewProxyHandler(cfg, p, nil, metrics.NewCollector()))
	defer server.Close()
	enc := json.NewEncoder(file)
	for repeat := 1; repeat <= 3; repeat++ {
		for _, workers := range []int{1, 8} {
			order := []string{"direct", "proxy"}
			if repeat%2 == 0 {
				order[0], order[1] = order[1], order[0]
			}
			for _, route := range order {
				url := backend.URL
				if route == "proxy" {
					url = server.URL
				}
				run := measureListener(t, url, workers, 10*time.Second)
				run.Route = route
				run.Repeat = repeat
				if err := enc.Encode(run); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

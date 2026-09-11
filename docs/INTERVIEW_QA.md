# FlowProxy — Interview Q&A

> Study these before any interview where you discuss FlowProxy. Every answer assumes the feature is **actually implemented and tested**. Do not claim things you haven't built.

---

## General / High-Level

### Q: What is FlowProxy?

A single-binary HTTP reverse proxy in Go. It sits in front of backend servers and handles traffic distribution (round-robin), per-client rate limiting (token bucket), automatic failure detection (health checks), and clean shutdown (draining in-flight requests). The main engineering challenge is that four different pieces of shared state are accessed concurrently by request goroutines and background goroutines, each requiring a different synchronization strategy.

### Q: Why did you build it?

My other projects (VoiceRecipe, GALILEO) show AI, full-stack, and product skills. FlowProxy adds a different signal: backend infrastructure, concurrency, networking, and systems thinking. The goal was to demonstrate that I can build a concurrent system where multiple goroutines coordinate safely over shared mutable state — and measure the performance cost.

### Q: What was the hardest part?

Getting the concurrency right. Not the algorithms (round-robin and token bucket are textbook), but composing them so that four shared mutable structures are accessed safely under concurrent load without data races, deadlocks, or goroutine leaks. The Go race detector found issues I wouldn't have caught by reading the code.

### Q: Is this production-ready?

No, and I wouldn't claim it is. It's a single-process learning project that demonstrates production *patterns*: health checking, graceful shutdown, rate limiting, structured logging, and metrics. A production proxy would need TLS, distributed rate limiting, configuration hot-reload, and years of battle-testing.

---

## Concurrency

### Q: What are the shared mutable structures and how do you synchronize them?

Four pieces:

1. **Backend pool** (health status) — `sync.RWMutex`. Many request goroutines read it to pick a backend; one health-checker goroutine writes it. RWMutex allows concurrent reads.
2. **Round-robin counter** — `atomic.Uint64`. It's a single integer, so an atomic increment is lock-free with near-zero overhead. No mutex needed.
3. **Rate limiter client map** — `sync.Mutex`. Maps client IPs to token buckets. Needs exclusive access for both reads and writes to avoid a TOCTOU race.
4. **Metrics counters** — `atomic.Int64`. Incremented on every request (hot path). Atomics avoid lock contention entirely.

### Q: Why sync.Mutex for the rate limiter instead of RWMutex?

The getOrCreate pattern has a TOCTOU (time-of-check-to-time-of-use) race with RWMutex:
1. Read lock → key not found → release
2. Write lock → create entry

Between steps 1 and 2, another goroutine can also see "not found" and create its own entry. Both get a fresh token bucket with full burst allowance, so the client effectively bypasses the rate limit. With a plain Mutex, the check and create happen atomically. The performance difference (~100ns contention) is unmeasurable against the ~1ms HTTP round-trip.

### Q: Why RWMutex for the backend pool but Mutex for the rate limiter?

Different read/write ratios and different correctness requirements. The backend pool has many concurrent readers (every request) and one infrequent writer (health checker every 5 seconds). RWMutex lets all readers proceed in parallel. The rate limiter map, on the other hand, frequently creates new entries (every new client IP is a write), and the getOrCreate must be atomic — which RWMutex doesn't guarantee.

### Q: How do you prevent goroutine leaks?

Every background goroutine (health checker, rate-limiter sweeper) accepts a `context.Context` and returns when the context is cancelled.

### Q: How does graceful shutdown work?

On SIGTERM: (1) set a "shutting down" flag so `/healthz` returns 503, (2) cancel the root context so background goroutines start exiting, (3) call `server.Shutdown()` which stops accepting new connections and waits for in-flight requests to finish (up to a 15-second deadline), (4) exit.

### Q: What's the critical mistake to avoid in shutdown?

Using the root context in request handlers. The root context cancels immediately on SIGTERM. If a handler derived its context from root instead of `r.Context()`, all in-flight requests would be cancelled instantly — defeating the graceful drain. `r.Context()` is managed by `server.Shutdown()` and only cancelled when the shutdown deadline expires.

---

## Rate Limiting

### Q: How does the token bucket algorithm work?

Each client gets a bucket that holds up to `burst` tokens. Tokens refill at `rate` per second. Each request consumes one token. If the bucket is empty, the request is rejected with 429. This allows short bursts (up to `burst` requests instantly) while enforcing an average rate over time.

### Q: How do you identify clients?

By IP address from `r.RemoteAddr`, with the port stripped via `net.SplitHostPort()`. Without stripping the port, every TCP connection (which gets a different ephemeral port) would get its own rate limiter, making per-IP limiting useless.

### Q: Why not use X-Forwarded-For?

It's trivially spoofable. Any client can send `X-Forwarded-For: 1.2.3.4` to pretend to be a different IP. `RemoteAddr` is the actual TCP peer — it can't be faked without controlling the network. Supporting trusted proxy headers is a post-MVP feature that requires a "trusted proxy" configuration.

### Q: What about memory growth from many unique IPs?

A sweeper goroutine runs periodically (default: every 60 seconds) and deletes entries for IPs that haven't been seen in the last 5 minutes. This bounds memory growth to `(unique IPs in last 5 minutes) × (size of rate.Limiter)`. The sweeper holds the mutex during its pass, but the pass is fast (just deleting map entries).

### Q: Why is Retry-After a fixed value instead of computed?

Computing it requires calling `Reserve()` on the rate limiter, which actually *reserves* (consumes) a token. If you use `Reserve()` just to peek at when the next token is available, you've silently consumed a token the client never got to use. Under sustained load at the limit, this makes the rate limiter stricter than configured. A fixed `Retry-After: 1` is correct, simple, and follows what most production rate limiters do.

### Q: How do you test the rate limiter without flaky timing?

`golang.org/x/time/rate.Limiter` has a method `AllowN(time.Time, n)` that accepts an explicit timestamp instead of using the wall clock. By passing controlled time values, tests are fully deterministic — no `time.Sleep` needed. For the sweeper, I inject a `func() time.Time` so the `lastSeen` timestamps are controlled too.

---

## Load Balancing

### Q: Why round-robin and not something smarter?

Round-robin is simple, predictable, and sufficient for the use case (a few local backends). More complex algorithms (weighted round-robin, least connections, consistent hashing) add implementation complexity without strengthening the concurrency thesis. Consistent hashing specifically has no use case here — there's no session affinity or cache requirement.

### Q: Is the round-robin distribution perfect?

No, and I'm explicit about that. With a global atomic counter and a variable-length healthy set, the distribution is approximate. When a backend goes unhealthy, the modulo over a different set length can temporarily skew distribution. It self-corrects within a few requests. My tests verify exact distribution only with a fixed healthy set; tests with dynamic health changes verify approximate evenness.

### Q: What happens when all backends are unhealthy?

`pool.Next()` returns an error, and the proxy returns 503 Service Unavailable with a JSON body. The health checker continues probing, and when a backend recovers (passes `recovery_threshold` consecutive checks), traffic automatically resumes.

---

## Health Checks

### Q: Active vs passive health checks — which do you use?

Active. A dedicated goroutine sends HTTP GET requests to each backend on a timer (default: every 5 seconds). Passive health checks (inferring health from request failures) are complementary but not sufficient — they only detect failures when real traffic hits the backend.

### Q: How do you handle flapping (backend alternating between healthy/unhealthy)?

Dual thresholds. A backend must fail `failure_threshold` (default: 3) *consecutive* checks to be marked unhealthy, and pass `recovery_threshold` (default: 2) consecutive checks to be marked healthy again. A single success resets the failure counter and vice versa. A backend alternating pass/fail will never accumulate enough consecutive results to transition.

### Q: Does the health checker share the proxy's HTTP transport?

No. It uses a separate `http.Client` with its own connection pool. Sharing would mix health-check connections with proxy connections, and under high proxy load, health checks might fail to get connections from an exhausted pool, causing false-negative health results.

---

## Timeouts and Reliability

### Q: Why no retries?

Retrying a `POST /transfer` can debit a bank account twice. Safe retries require idempotency keys or a method-aware retry policy (only retry GET/HEAD). That complexity isn't worth the risk for this project. Being able to explain *why I chose not to retry* demonstrates more engineering judgment than implementing unsafe retries.

### Q: How do request timeouts work?

The proxy handler wraps `r.Context()` with `context.WithTimeout(r.Context(), requestTimeout)`. This creates a deadline that propagates through the reverse proxy to the backend request. If the backend doesn't respond in time, the context is cancelled, the upstream request is aborted, and the client gets 504 Gateway Timeout.

### Q: Why is WriteTimeout set to zero?

`http.Server.WriteTimeout` is a hard deadline on the entire response. A streaming response that takes longer than that deadline gets killed mid-stream. Setting it to zero disables the server-level timeout. Instead, `proxy.request_timeout` (via context) bounds the request lifecycle without interfering with legitimate long-running responses.

---

## Testing

### Q: How do you verify there are no race conditions?

`go test -race ./...` on every single test run. The Go race detector instruments memory accesses at runtime and flags any unsynchronized concurrent read/write to the same variable. It's sampling-based (so it can miss races that don't occur during the test), but it's the standard tool and it's caught real issues in this project.

### Q: What does your benchmark actually measure?

I measure proxy overhead by running `go test -bench` with Go's built-in benchmarking tool. It runs concurrent requests against the proxy and the test backend, reporting allocations and nanoseconds per operation. I compare the overhead of `BenchmarkProxyHandler_ServeHTTP` to direct backend access, but mainly focus on allocations per request.

### Q: How do you avoid misleading benchmarks?

Always compare against a baseline. Use a trivial backend so I'm measuring the proxy, not the backend. Run multiple times, report the median. Document the hardware. Don't claim "handles N connections" without specifying the machine. Don't benchmark under other system load.

---

## Design Tradeoffs

### Q: Why only 2 external dependencies?

`gopkg.in/yaml.v3` for config parsing and `golang.org/x/time/rate` for the token bucket. Everything else is standard library. Minimal dependencies show that I understand the tools, not just the frameworks. It also makes the project easy to build and audit.

### Q: Why not use a popular HTTP router like chi or gorilla/mux?

Go 1.22's `http.ServeMux` supports method-based routing (`GET /path`) natively. I have exactly two admin routes. A third-party router adds a dependency for zero benefit.

### Q: What would you add if you had more time?

Weighted round-robin (to send more traffic to stronger backends), circuit breaker (to stop probing a backend that's been failing for a while), and configuration hot-reload via SIGHUP. Each of these adds genuine value but wasn't worth the complexity for MVP.

---

<!-- UPDATE: Add new Q&A sections as features are completed and you discover new talking points -->

# FlowProxy — Architecture

## Request Flow

Every HTTP request goes through this pipeline:

```
Client Request
     │
     ▼
┌──────────────┐
│  ServeMux    │──→ GET /flowproxy/healthz → 200 OK
│  (routing)   │──→ GET /flowproxy/metrics → JSON stats
└──────┬───────┘
       │ (everything else)
       ▼
┌──────────────┐
│ Rate Limiter │──→ Over limit? → 429 Too Many Requests
│ (per-IP)     │
└──────┬───────┘
       │ (allowed)
       ▼
┌──────────────┐
│ Pool.Next()  │──→ No healthy backend? → 503 Service Unavailable
│ (round-robin)│
└──────┬───────┘
       │ (backend selected)
       ▼
┌──────────────┐
│ ReverseProxy │──→ Backend down? → 502 Bad Gateway
│ (forwarding) │──→ Too slow? → 504 Gateway Timeout
└──────┬───────┘
       │
       ▼
  Backend Server
       │
       ▼
  Response streams back to client
```

## Package Structure

```
cmd/
  flowproxy/main.go     — starts everything, wires components, handles shutdown
  echoserver/main.go    — tiny test backend that echoes requests

internal/
  config/               — loads and validates YAML config
  proxy/                — the HTTP handler that ties everything together
  pool/                 — backend list + health state + round-robin selection
  ratelimit/            — per-client token buckets + stale entry cleanup
  health/               — periodic backend health checking
  metrics/              — request counters and latency histogram

testutil/               — mock backend servers for testing
```

**Why only 6 internal packages?** Each has one clear job. We deliberately avoided splitting things further (no separate `middleware/`, `admin/`, `server/`, `balancer/` packages) because that would add indirection without reducing complexity.

## Concurrency Model

This is the core of the project. There are exactly **4 shared mutable structures**:

### 1. Backend Pool — `sync.RWMutex`

The backend pool stores which backends exist and whether each is healthy.

- **Readers:** Every incoming request (calls `pool.Next()` to pick a backend)
- **Writer:** The health checker goroutine (updates health status)
- **Why RWMutex:** Many readers, one writer. RWMutex lets all request goroutines read concurrently while the health checker gets exclusive access for writes.
- **Key rule:** The read lock is held only long enough to copy the healthy URLs — never across an HTTP request.

### 2. Round-Robin Counter — `atomic.Uint64`

A single integer that increments for every request to rotate through backends.

- **Why atomic instead of mutex:** It's one number. `atomic.Add` is lock-free and has near-zero overhead. No need for a mutex.
- **Caveat:** When the number of healthy backends changes (failover), the modulo produces slightly uneven distribution for a few requests. This is acceptable and documented.

### 3. Rate Limiter Map — `sync.Mutex`

A `map[string]*rate.Limiter` that stores one token bucket per client IP.

- **Why Mutex (not RWMutex):** The "check if exists, create if not" pattern has a race condition with RWMutex (two goroutines can both see "not found" and both create a new entry, resetting the burst limit). Plain Mutex eliminates this.
- **Sweeper goroutine:** Runs periodically to delete entries for clients that haven't been seen recently, preventing unbounded memory growth.

### 4. Metrics Counters — `atomic.Int64`

Request counts, status code buckets, latency histogram buckets.

- **Why atomics:** These are incremented on every request (hot path). A mutex here would create contention. Atomic operations are lock-free.

## Goroutine Inventory

At runtime, FlowProxy has exactly these goroutines:

1. **Main** — orchestration, signal handling, shutdown
2. **HTTP server** — accepts connections, spawns per-request goroutines
3. **Health checker** — periodic backend probing (one goroutine)
4. **Rate limiter sweeper** — periodic stale entry cleanup (one goroutine)

All background goroutines accept a `context.Context` and exit when it's cancelled. Shutdown handles in-flight requests gracefully, while background tasks stop via context.

## Graceful Shutdown

```
SIGTERM received
  → Set "shutting down" flag (healthz starts returning 503)
  → Cancel root context (health checker and sweeper start exiting)
  → server.Shutdown() (stops accepting new connections, waits for in-flight requests)
  → Exit
```

## Key Design Decisions

| Decision | Why |
|---|---|
| No retries | Retrying a POST can duplicate a bank transfer. Fail fast with 502. |
| `RemoteAddr` for rate limiting, not `X-Forwarded-For` | XFF is trivially spoofable. RemoteAddr is the real TCP peer. |
| Port stripped from RemoteAddr | Ephemeral ports differ per connection — including port = per-connection limit = useless. |
| `WriteTimeout: 0` | A nonzero value kills streaming responses. Request timeout via context instead. |
| Fixed `Retry-After: 1` | Computing it via `Reserve()` silently consumes a token. Fixed value is correct and simple. |
| `Healthy()` returns `[]*url.URL` not `[]*Backend` | Returning Backend pointers lets callers read mutable fields without the lock = data race. |
| Round-robin is approximate | With a dynamic backend set, counter-modulo can't guarantee perfect distribution. Honest about it. |
| Only 1 interface (`BackendSelector`) | Interfaces with one implementation add ceremony. Extract when testing demands it. |
| 2 external dependencies | Minimal deps = you understand the tools, not just the frameworks. |

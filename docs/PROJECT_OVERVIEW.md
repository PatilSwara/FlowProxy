# FlowProxy — Project Overview

## What is it?

FlowProxy is a **reverse proxy** written in Go. You put it in front of your backend servers, and it:

1. **Distributes traffic** — sends requests to your backends in a round-robin pattern
2. **Rate-limits clients** — stops any single IP from flooding your servers
3. **Detects failures** — if a backend crashes, FlowProxy stops sending traffic to it
4. **Recovers automatically** — when the crashed backend comes back, traffic resumes
5. **Shuts down cleanly** — requests in progress finish before the process exits

```
Client → FlowProxy → Backend 1
                    → Backend 2
                    → Backend 3
```

## Why does this project exist?

To demonstrate **systems engineering skills** that are different from my other projects (VoiceRecipe = AI/speech, GALILEO = AI/EdTech). FlowProxy shows:

- Concurrent programming with shared mutable state
- Network programming and HTTP internals
- Reliability patterns (health checks, graceful shutdown, timeouts)
- Performance measurement and honest benchmarking

## What makes it non-trivial?

The individual algorithms (round-robin, token bucket) are textbook. What's hard is **composing them correctly under concurrency:**

- The backend pool is read by every request and written by the health checker — simultaneously
- The rate-limiter map grows with every new client IP and must be cleaned up without races
- Shutting down must drain in-flight requests while stopping background goroutines
- All of this must be verified with Go's race detector

There are **four distinct pieces of shared mutable state**, each with a different synchronization strategy (RWMutex, Mutex, atomics). Getting all four correct at once is the real challenge.

## What it is NOT

- Not a distributed system (single process, no Redis/Kafka/etc.)
- Not production-ready (it's a learning project demonstrating production *patterns*)
- Not a replacement for Nginx/Envoy/Traefik
- Not built from scratch — uses Go's `httputil.ReverseProxy` (stdlib) honestly

## Tech stack

| What | Choice | Why |
|---|---|---|
| Language | Go 1.22+ | Best fit for concurrent network services. Race detector. |
| Reverse proxy | `net/http/httputil` | Standard library, battle-tested |
| Rate limiting | `golang.org/x/time/rate` | Official Go extended library, thread-safe |
| Config | `gopkg.in/yaml.v3` | Standard YAML for Go |
| Logging | `log/slog` | Standard library since Go 1.21 |
| Total external deps | **2** | Minimal dependencies is intentional |

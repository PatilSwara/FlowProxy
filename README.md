# FlowProxy

FlowProxy is a single-binary HTTP reverse proxy in Go demonstrating concurrent shared-state management, reliability patterns (health checks, graceful shutdown, rate limiting), and systems engineering.

See the [Project Overview](docs/PROJECT_OVERVIEW.md) for more details.

## Run locally

With Go 1.26 or newer, start three example backends from the repository root. Run each command in a separate terminal.

```sh
go run ./cmd/echoserver -port 8081
go run ./cmd/echoserver -port 8082
go run ./cmd/echoserver -port 8083
```

Start the proxy in another terminal:

```sh
go run ./cmd/flowproxy -config configs/flowproxy.yaml
```

Open <http://localhost:8080/> to see which backend handled a request. Open <http://localhost:8080/flowproxy/metrics> to inspect backend health and request counters.

## Testing

```bash
go test -race ./...
```

## Measure failover

From the repository root, run the following with Python 3.9+, Go and Git on your PATH. Use a fresh output directory. The script starts and cleans up its own proxy and loopback backends.

```sh
python experiments/failover.py failover-results --parallel
```

The harness sends about five GET requests per second to each three-backend proxy. It stops one backend just after a successful health check, waits 30 seconds, then restarts it. In a local run with three trials per setting and a fixed one-second probe timeout:

| Probe interval | Scheduled probes per backend per minute | Median time to mark unhealthy | Median HTTP 502s per outage |
|---|---:|---:|---:|
| 5 s | 12 | 15.13 s | 25 |
| 2 s | 30 | 6.11 s | 10 |

The shorter interval detected this process stop sooner at the cost of more health checks. Inspect `results.json` in the output directory for individual trials. Omit `--parallel` to run trials sequentially.

To compare direct and proxied loopback HTTP traffic, set `FLOWPROXY_LISTENER_RESULTS` to a fresh **absolute output filename** and run `go test -count=1 -run '^TestListenerExperiment$' ./testutil`. The test reports successful requests per second, client p95 latency, and HTTP status counts for one and eight workers.

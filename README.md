# FlowProxy

FlowProxy is a single-binary HTTP reverse proxy in Go demonstrating concurrent shared-state management, reliability patterns (health checks, graceful shutdown, rate limiting), and systems engineering.

See the [Project Overview](docs/PROJECT_OVERVIEW.md) for more details.

## Quick Start

```bash
# Build
make build

# Run the proxy
make run

# Run a test echo server on port 8081
make echo
```

## Testing

```bash
go test -race ./...
```

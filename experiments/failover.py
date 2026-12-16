"""Measure FlowProxy failover against three disposable local echo servers."""

import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from datetime import datetime, timezone
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import socket
import statistics
import subprocess
import sys
import tempfile
import time

clock = time.monotonic


def echo(port):
    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def do_GET(self):
            body = json.dumps({"server_port": port}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            if self.path == "/probe":
                print(clock(), flush=True)

        def log_message(self, *args):
            pass

    with ThreadingHTTPServer(("127.0.0.1", port), Handler) as server:
        server.serve_forever()


def get(port, path):
    client = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
    try:
        client.request("GET", path)
        response = client.getresponse()
        data = response.read()
        return response.status, json.loads(data) if response.status == 200 else {}
    finally:
        client.close()


def reserve_ports(count):
    ports = ExitStack()
    with ports:
        sockets = [ports.enter_context(socket.socket()) for _ in range(count)]
        for sock in sockets:
            sock.bind(("127.0.0.1", 0))
        return [sock.getsockname()[1] for sock in sockets]


def stop(process):
    if process.poll() is None:
        process.kill()
    process.wait(timeout=5)


def trial(folder, binary, interval, ports):
    folder.mkdir()
    front, *backends = ports
    victim = backends[0]
    config = Path("configs/flowproxy.yaml").read_text()
    config = config.replace('":8080"', f'"127.0.0.1:{front}"')
    for old, new in zip(range(8081, 8084), backends):
        config = config.replace(f"localhost:{old}", f"127.0.0.1:{new}")
    config = config.replace("  interval: 5s", f"  interval: {interval}s")
    config = config.replace("  timeout: 2s", "  timeout: 1s")
    config = config.replace('  path: "/"', '  path: "/probe"')
    cfg = folder / "config.yaml"
    cfg.write_text(config)
    with ExitStack() as cleanup:

        def launch(log, command):
            stream = cleanup.enter_context(log.open("ab", buffering=0))
            proc = subprocess.Popen(command, stdout=stream, stderr=stream)
            cleanup.callback(stop, proc)
            return proc

        def ready(port, path, proc):
            deadline = clock() + 6
            while clock() < deadline and proc.poll() is None:
                try:
                    if get(port, path)[0] == 200:
                        return
                except OSError:
                    time.sleep(0.04)
            raise RuntimeError(
                f"Local service failed startup on port {port}; see {folder}"
            )

        def start_echo(port):
            proc = launch(
                folder / f"backend-{port}.log",
                [sys.executable, str(Path(__file__).resolve()), "--echo", str(port)],
            )
            ready(port, "/ready", proc)
            return proc

        target = start_echo(victim)
        for port in backends[1:]:
            start_echo(port)
        proxy = launch(folder / "proxy.log", [str(binary), "-config", str(cfg)])
        ready(front, "/flowproxy/healthz", proxy)
        probe_log = folder / f"backend-{victim}.log"
        start = clock()
        next_request = start
        seen = set()
        events = {}
        observations = []
        last_probe = None
        while clock() - start < 115:
            now = clock() - start
            if proxy.poll() is not None:
                raise RuntimeError(f"Proxy exited; see {folder}")
            if "stop" not in events:
                lines = probe_log.read_text().splitlines()
                probe = float(lines[-1]) if lines else None
                if probe != last_probe and now >= 30 and seen == set(backends):
                    events["last_probe"] = probe - start
                    stop(target)
                    events["stop"] = clock() - start
                last_probe = probe
            elif "ready" not in events and now - events["stop"] >= 30:
                start_echo(victim)
                events["ready"] = clock() - start
            if clock() >= next_request:
                sent = clock() - start
                next_request = max(next_request + 0.2, clock() + 0.19)
                try:
                    status, body = get(front, "/work")
                except (OSError, http.client.HTTPException):
                    status, body = 0, {}
                port = body.get("server_port")
                observations.append(
                    {
                        "sent": sent,
                        "received": clock() - start,
                        "status": status,
                        "backend": port,
                    }
                )
                if status == 200:
                    seen.add(port)
                    if port == victim and "ready" in events:
                        events.setdefault("first_routed", clock() - start)
                _, snapshot = get(front, "/flowproxy/metrics")
                healthy = next(
                    item["healthy"]
                    for item in snapshot["backends"]
                    if item["url"].endswith(f":{victim}")
                )
                if "stop" in events and not healthy:
                    events.setdefault("evicted", clock() - start)
                if "evicted" in events and healthy:
                    events.setdefault("reentered", clock() - start)
            if "ready" in events and now - events["ready"] >= 30:
                break
            time.sleep(0.02)
        (folder / "trace.json").write_text(
            json.dumps({"events": events, "requests": observations}, indent=2)
        )
        if set(events) != {
            "last_probe",
            "stop",
            "ready",
            "first_routed",
            "evicted",
            "reentered",
        }:
            raise RuntimeError(f"Incomplete trial; see {folder}")
        outage = Counter(
            row["status"]
            for row in observations
            if events["stop"] <= row["sent"] < events["ready"]
        )
        return {
            "interval": interval,
            "outage_statuses": dict(outage),
            "probe_to_stop_s": events["stop"] - events["last_probe"],
            "detection_s": events["evicted"] - events["stop"],
            "routed_after_ready_s": events["first_routed"] - events["ready"],
            "scheduled_probes_per_backend_min": 60 / interval,
            "http_5xx": sum(n for status, n in outage.items() if 500 <= status < 600),
        }


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("out", type=Path, nargs="?")
    p.add_argument("--echo", type=int, help=argparse.SUPPRESS)
    p.add_argument(
        "--parallel",
        action="store_true",
        help="Run the six low-rate trials on distinct ports",
    )
    args = p.parse_args()
    if args.echo:
        echo(args.echo)
        return
    if not args.out:
        p.error("Supply a new output directory")
    out = args.out.resolve()
    out.mkdir()
    go = os.environ.get("GO_BINARY", "go")
    metadata = {
        "go": subprocess.check_output([go, "version"], text=True).strip(),
        "commit": subprocess.check_output(
            ["git", "rev-parse", "HEAD"], text=True
        ).strip(),
        "parallel": args.parallel,
        "started_utc": datetime.now(timezone.utc).isoformat(),
    }
    cases = [(5, 1), (2, 1), (2, 2), (5, 2), (5, 3), (2, 3)]
    ports = reserve_ports(4 * len(cases))
    rows = []
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / ("flowproxy.exe" if os.name == "nt" else "flowproxy")
        subprocess.run([go, "build", "-o", str(binary), "./cmd/flowproxy"], check=True)
        with ThreadPoolExecutor(max_workers=6 if args.parallel else 1) as pool:
            futures = [
                pool.submit(
                    trial,
                    out / f"trial-{rep}-{interval}s",
                    binary,
                    interval,
                    ports[i * 4 : i * 4 + 4],
                )
                for i, (interval, rep) in enumerate(cases)
            ]
            for (_, rep), future in zip(cases, futures):
                rows.append(dict(future.result(), repeat=rep))
                (out / "results.json").write_text(
                    json.dumps({"metadata": metadata, "trials": rows}, indent=2)
                )
    for interval in (5, 2):
        print(
            interval,
            "second interval. Median 5xx responses:",
            statistics.median(r["http_5xx"] for r in rows if r["interval"] == interval),
        )


if __name__ == "__main__":
    main()

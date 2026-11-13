#!/usr/bin/env python3
from __future__ import annotations

import argparse
import datetime
import json
import math
import os
import socket
import subprocess
import sys
import threading
import time
from pathlib import Path

import e2e_tcp_perf as perf
import e2e_tcp_single as single


class HoldEchoServer(single.ThreadedEchoServer):
    request_queue_size = 1024


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Measure simultaneous TCP connection cost through one frps/frpc session.",
    )
    parser.add_argument("--concurrency", type=int, default=256, help="Simultaneous public TCP connections.")
    parser.add_argument("--hold-seconds", type=float, default=5.0, help="How long to keep connections open.")
    parser.add_argument("--timeout", type=float, default=30.0, help="Per-connection timeout.")
    parser.add_argument("--output-dir", help="Directory used for logs and reports.")
    parser.add_argument("--tls-cert", help="PEM certificate used to enable frpc TLS on the control port.")
    parser.add_argument("--tls-key", help="PEM private key matching --tls-cert.")
    parser.add_argument(
        "--server-host",
        default="127.0.0.1",
        help="Host used by frpc to reach frps. Must match the certificate SAN when TLS is enabled.",
    )
    parser.add_argument("--frps-bin", help="Existing frps binary path.")
    parser.add_argument("--frpc-bin", help="Existing frpc binary path.")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    if args.concurrency <= 0:
        raise ValueError("--concurrency must be positive")
    if args.hold_seconds <= 0:
        raise ValueError("--hold-seconds must be positive")

    script_path = Path(__file__).resolve()
    repo_root = script_path.parent.parent
    output_dir = resolve_output_dir(args, repo_root)
    output_dir.mkdir(parents=True, exist_ok=True)
    data_dir = output_dir / "data"
    db_path = data_dir / "frps.sqlite"
    config_path = data_dir / "config.json"
    frps_log = output_dir / "frps.log"
    frpc_log = output_dir / "frpc.log"

    binary_args = argparse.Namespace(
        frps_bin=args.frps_bin,
        frpc_bin=args.frpc_bin,
        target_mode="python",
        perf_target_bin=None,
    )
    processes: list[perf.ManagedProcess] = []
    echo_handle: single.EchoServerHandle | None = None
    sampler: perf.ProcessSampler | None = None

    stage = "prepare"
    try:
        print(f"[stage] {stage}")
        binaries = perf.build_or_resolve_binaries(binary_args, repo_root, output_dir)
        ports = perf.allocate_ports()
        token = perf.build_token_material()
        perf.init_sqlite_db(db_path)
        perf.write_frps_config(config_path, db_path, ports, "info")

        if args.tls_cert:
            if not args.tls_key:
                raise ValueError("--tls-key is required with --tls-cert")
            stage = "bootstrap schema for entry certificate"
            print(f"[stage] {stage}")
            bootstrap = perf.start_process(
                name="frps-bootstrap",
                command=[str(binaries["frps"])],
                cwd=output_dir,
                log_path=output_dir / "frps-bootstrap.log",
            )
            perf.wait_http_ready(
                url=f"http://127.0.0.1:{ports.management}/readyz",
                timeout_seconds=args.timeout,
                processes=[bootstrap],
            )
            perf.wait_sqlite_schema(db_path, min(args.timeout, 15.0))
            perf.terminate_process(bootstrap)

            stage = "seed entry certificate"
            print(f"[stage] {stage}")
            perf.seed_entry_certificate(
                db_path,
                Path(args.tls_cert).resolve(),
                Path(args.tls_key).resolve(),
                "frpc_tls",
            )

        stage = "start frps"
        print(f"[stage] {stage}")
        frps = perf.start_process(
            name="frps",
            command=[str(binaries["frps"])],
            cwd=output_dir,
            log_path=frps_log,
        )
        processes.append(frps)
        perf.wait_http_ready(f"http://127.0.0.1:{ports.management}/readyz", args.timeout, processes)
        perf.wait_log_contains(frps_log, "frpc control listener ready", args.timeout, processes)
        perf.wait_sqlite_schema(db_path, min(args.timeout, 15.0))
        perf.seed_runtime_data(db_path, token, ports)

        stage = "start echo server"
        print(f"[stage] {stage}")
        echo_handle = run_hold_echo_server("127.0.0.1", ports.target)

        stage = "start frpc"
        print(f"[stage] {stage}")
        frpc = perf.start_process(
            name="frpc",
            command=[
                str(binaries["frpc"]),
                "--server",
                f"{args.server_host}:{ports.control}",
                "--key",
                token.token_value,
                *(["--tls"] if args.tls_cert else []),
            ],
            cwd=repo_root / "frpc",
            log_path=frpc_log,
        )
        processes.append(frpc)
        perf.wait_log_contains(frps_log, "frpc control login succeeded", args.timeout, processes)
        perf.wait_log_contains(frps_log, "config acknowledged", args.timeout, processes)
        perf.wait_log_contains(frps_log, "tcp tunnel listener ready", args.timeout, processes)
        perf.wait_log_contains(frpc_log, "登录成功", args.timeout, processes)
        perf.wait_log_contains(frpc_log, "领取配置", args.timeout, processes)

        ready_before = count_log_occurrences(frps_log, "tcp work connection ready")
        sampler = perf.ProcessSampler({"frps": frps, "frpc": frpc}, 1.0)
        sampler.start()

        stage = "run hold workload"
        print(f"[stage] {stage}")
        result = run_hold_workload(
            host="127.0.0.1",
            port=ports.remote,
            concurrency=args.concurrency,
            hold_seconds=args.hold_seconds,
            timeout_seconds=args.timeout,
        )

        stage = "collect metrics"
        print(f"[stage] {stage}")
        ready_during = count_log_occurrences(frps_log, "tcp work connection ready")
        established, time_wait = count_remote_port_conns(ports.control)
        frps_snapshot = perf.read_process_snapshot(frps.popen.pid)
        frpc_snapshot = perf.read_process_snapshot(frpc.popen.pid)
        process_summary = sampler.stop() if sampler is not None else {}
        sampler = None

        report = {
            "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
            "concurrency": args.concurrency,
            "hold_seconds": args.hold_seconds,
            "output_dir": str(output_dir),
            "ports": {
                "control": ports.control,
                "management": ports.management,
                "remote": ports.remote,
                "target": ports.target,
            },
            "workload": result,
            "work_connections": {
                "ready_before": ready_before,
                "ready_during": ready_during,
                "delta": ready_during - ready_before,
                "delta_per_connection": (ready_during - ready_before) / args.concurrency,
            },
            "frpc_sockets_to_control": {
                "established": established,
                "time_wait": time_wait,
            },
            "process": {
                "frps": process_snapshot(frps_snapshot),
                "frpc": process_snapshot(frpc_snapshot),
                "summary": process_summary,
            },
        }

        report_json = output_dir / "report.json"
        report_md = output_dir / "report.md"
        report_json.write_text(json.dumps(report, indent=2), encoding="utf-8")
        report_md.write_text(render_markdown(report), encoding="utf-8")

        print("[ok] tcp concurrency baseline completed")
        print(f"[info] output_dir={output_dir}")
        print(f"[info] report_json={report_json}")
        print(f"[info] report_md={report_md}")
        print(
            "[info] connected="
            f"{result['connected']}/{args.concurrency} "
            f"work_ready_delta={ready_during - ready_before} "
            f"established_to_control={established} "
            f"connect_p50_ms={result['connect_ms']['p50']:.2f}"
        )
        return 0
    except Exception as exc:
        print(f"[FAIL] stage={stage}: {exc}", file=sys.stderr)
        print(f"[FAIL] output_dir={output_dir}", file=sys.stderr)
        perf.dump_process_logs(processes)
        return 1
    finally:
        if sampler is not None:
            try:
                sampler.stop()
            except Exception:
                pass
        if echo_handle is not None:
            echo_handle.server.shutdown()
            echo_handle.server.server_close()
            echo_handle.thread.join(timeout=5.0)
        perf.cleanup(processes, None)


def resolve_output_dir(args: argparse.Namespace, repo_root: Path) -> Path:
    if args.output_dir:
        return Path(args.output_dir).resolve()
    timestamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S-%f")
    return (repo_root / "test" / "tmp" / f"tcp-concurrency-{timestamp}").resolve()


def run_hold_echo_server(host: str, port: int) -> single.EchoServerHandle:
    server = HoldEchoServer((host, port), single.EchoRequestHandler)
    thread = threading.Thread(target=server.serve_forever, name="hold-echo-server", daemon=True)
    thread.start()
    return single.EchoServerHandle(server=server, thread=thread)


def run_hold_workload(
    host: str,
    port: int,
    concurrency: int,
    hold_seconds: float,
    timeout_seconds: float,
) -> dict[str, object]:
    barrier = threading.Barrier(concurrency + 1)
    stop_event = threading.Event()
    lock = threading.Lock()
    latencies: list[float] = []
    errors: list[str] = []
    sockets: list[socket.socket] = []

    def worker(index: int) -> None:
        conn: socket.socket | None = None
        try:
            payload = (f"hold-{index:05d}-".encode("ascii") * 128)[:1024]
            started_at = time.perf_counter()
            conn = socket.create_connection((host, port), timeout=timeout_seconds)
            conn.settimeout(timeout_seconds)
            conn.sendall(payload)
            echo = recv_exact(conn, len(payload), timeout_seconds)
            if echo != payload:
                raise RuntimeError(f"echo mismatch for connection {index}")
            latency = time.perf_counter() - started_at
            with lock:
                latencies.append(latency)
                sockets.append(conn)
            barrier.wait(timeout=timeout_seconds)
            stop_event.wait(timeout=hold_seconds + timeout_seconds)
        except Exception as exc:
            with lock:
                errors.append(f"{type(exc).__name__}: {exc}")
            try:
                barrier.abort()
            except Exception:
                pass
            if conn is not None:
                try:
                    conn.close()
                except OSError:
                    pass
        finally:
            if conn is not None and stop_event.is_set():
                try:
                    conn.close()
                except OSError:
                    pass

    threads = [threading.Thread(target=worker, args=(index,), daemon=True) for index in range(concurrency)]
    connect_batch = 64
    for offset in range(0, len(threads), connect_batch):
        for thread in threads[offset : offset + connect_batch]:
            thread.start()
        time.sleep(0.05)

    barrier.wait(timeout=timeout_seconds)
    time.sleep(1.0)
    held_at = time.time()

    stop_event.set()
    for thread in threads:
        thread.join(timeout=timeout_seconds)
    for conn in sockets:
        try:
            conn.close()
        except OSError:
            pass

    return {
        "connected": len(latencies),
        "errors": errors[:20],
        "error_count": len(errors),
        "held_at": held_at,
        "connect_ms": percentile_summary([value * 1000.0 for value in latencies]),
    }


def recv_exact(conn: socket.socket, size: int, timeout_seconds: float) -> bytes:
    deadline = time.time() + timeout_seconds
    buffer = bytearray()
    while len(buffer) < size:
        if time.time() > deadline:
            raise TimeoutError(f"timed out after {len(buffer)}/{size} bytes")
        chunk = conn.recv(size - len(buffer))
        if not chunk:
            break
        buffer.extend(chunk)
    return bytes(buffer)


def percentile_summary(values: list[float]) -> dict[str, float]:
    if not values:
        return {"min": 0.0, "p50": 0.0, "p95": 0.0, "max": 0.0}
    ordered = sorted(values)
    return {
        "min": ordered[0],
        "p50": percentile(ordered, 0.50),
        "p95": percentile(ordered, 0.95),
        "max": ordered[-1],
    }


def percentile(ordered: list[float], ratio: float) -> float:
    if not ordered:
        return 0.0
    index = min(int(math.ceil(len(ordered) * ratio)) - 1, len(ordered) - 1)
    return ordered[max(index, 0)]


def count_log_occurrences(path: Path, needle: str) -> int:
    try:
        return path.read_text(encoding="utf-8", errors="replace").count(needle)
    except OSError:
        return 0


def count_remote_port_conns(port: int) -> tuple[int, int]:
    if os.name == "nt":
        result = subprocess.run(
            ["netstat", "-ano", "-p", "tcp"],
            capture_output=True,
            text=True,
            check=False,
        )
        established = 0
        time_wait = 0
        suffix = f":{port}"
        for line in result.stdout.splitlines():
            parts = line.split()
            if len(parts) < 5 or parts[0].upper() != "TCP":
                continue
            remote = parts[2]
            state = parts[3]
            if not remote.endswith(suffix):
                continue
            if state == "ESTABLISHED":
                established += 1
            elif state == "TIME_WAIT":
                time_wait += 1
        return established, time_wait

    result = subprocess.run(["ss", "-tan"], capture_output=True, text=True, check=False)
    established = 0
    time_wait = 0
    suffix = f":{port}"
    for line in result.stdout.splitlines():
        parts = line.split()
        if len(parts) < 5:
            continue
        peer = parts[4]
        state = parts[0]
        if not peer.endswith(suffix):
            continue
        if state == "ESTAB":
            established += 1
        elif state == "TIME-WAIT":
            time_wait += 1
    return established, time_wait


def process_snapshot(snapshot: perf.ProcessSnapshot | None) -> dict[str, float | int | None]:
    if snapshot is None:
        return {"rss_bytes": None, "cpu_seconds": None}
    return {"rss_bytes": snapshot.rss_bytes, "cpu_seconds": snapshot.cpu_seconds}


def render_markdown(report: dict[str, object]) -> str:
    workload = report["workload"]
    work = report["work_connections"]
    sockets = report["frpc_sockets_to_control"]
    process = report["process"]
    frps = process["frps"]
    frpc = process["frpc"]
    latency = workload["connect_ms"]

    return f"""# TCP 并发基线

- 并发连接：`{report['concurrency']}`
- 保持时间：`{report['hold_seconds']}` s
- 成功建链：`{workload['connected']}/{report['concurrency']}`
- 建链错误：`{workload['error_count']}`
- 建链耗时 ms：p50 `{latency['p50']:.2f}`，p95 `{latency['p95']:.2f}`，max `{latency['max']:.2f}`
- `tcp work connection ready`：运行前 `{work['ready_before']}`，保持期间 `{work['ready_during']}`，增量 `{work['delta']}`
- 每条公网连接新增 work 连接：`{work['delta_per_connection']:.3f}`
- frpc 到控制端口的 ESTABLISHED：`{sockets['established']}`，TIME_WAIT：`{sockets['time_wait']}`
- frps RSS：`{frps['rss_bytes']}` bytes
- frpc RSS：`{frpc['rss_bytes']}` bytes

## 判断

- 增量接近并发数时，说明当前仍是「一条公网连接对应一条 work 连接」。
- 增量明显小于并发数时，说明 work 连接复用已经覆盖并发流。
"""


if __name__ == "__main__":
    sys.exit(main())

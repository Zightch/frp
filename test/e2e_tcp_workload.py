from __future__ import annotations

import argparse
import math
import socket
import threading
import time
from collections import Counter
from collections.abc import Callable
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from socketserver import BaseRequestHandler, ThreadingMixIn, TCPServer

from e2e_common import ManagedProcess, ensure_processes_alive, make_sized_payload


LINE_LIMIT_BYTES = 256
TRANSFER_CHUNK_BYTES = 64 * 1024
DEFAULT_TRANSFER_WRITE_CHUNK_BYTES = 64 * 1024
DEFAULT_TRANSFER_WRITE_BURST_CHUNKS = 0
DEFAULT_TRANSFER_WRITE_BURST_PAUSE_MICROS = 0


@dataclass
class PerfTargetHandle:
    server: "ThreadedPerfTargetServer"
    thread: threading.Thread


@dataclass(frozen=True)
class TransferPattern:
    write_chunk_bytes: int
    burst_chunks: int
    burst_pause_micros: int


class ThreadedPerfTargetServer(ThreadingMixIn, TCPServer):
    allow_reuse_address = True
    daemon_threads = True
    request_queue_size = 1024
    request_timeout = 60.0


class PerfTargetRequestHandler(BaseRequestHandler):
    def handle(self) -> None:
        self.request.settimeout(self.server.request_timeout)
        command_line = read_line(self.request, LINE_LIMIT_BYTES)
        if not command_line:
            return

        try:
            command, byte_count, pattern = parse_perf_command(command_line)
        except ValueError:
            return

        if command == "ECHO":
            payload = read_exact(self.request, byte_count)
            self.request.sendall(payload)
            return

        if command == "UPLOAD":
            read_exact_into_sink(self.request, byte_count)
            self.request.sendall(f"OK {byte_count}\n".encode("ascii"))
            return

        if command == "DOWNLOAD":
            send_patterned_payload(self.request, byte_count, b"x", pattern)
            return

        if command == "SINK":
            read_exact_into_sink(self.request, byte_count)
            return


def run_perf_target_server(host: str, port: int) -> PerfTargetHandle:
    server = ThreadedPerfTargetServer((host, port), PerfTargetRequestHandler)
    thread = threading.Thread(target=server.serve_forever, name="perf-target", daemon=True)
    thread.start()
    return PerfTargetHandle(server=server, thread=thread)


def measure_requests(
    request: Callable[[], None],
    concurrency: int,
    timeout_seconds: float,
    processes: list[ManagedProcess],
    duration_seconds: float | None = None,
) -> tuple[list[float], Counter[str], float]:
    """Run once per worker for transfers, or repeatedly for a timed stability run."""
    barrier = threading.Barrier(concurrency + 1, timeout=timeout_seconds)
    started_at = 0.0

    def worker() -> tuple[list[float], Counter[str]]:
        durations: list[float] = []
        errors: Counter[str] = Counter()
        barrier.wait()
        while duration_seconds is None or time.perf_counter() - started_at < duration_seconds:
            start = time.perf_counter()
            try:
                request()
            except Exception as exc:
                ensure_processes_alive(processes)
                errors[normalize_error(exc)] += 1
            else:
                durations.append(time.perf_counter() - start)
            if duration_seconds is None:
                break
        return durations, errors

    with ThreadPoolExecutor(max_workers=concurrency) as pool:
        futures = [pool.submit(worker) for _ in range(concurrency)]
        started_at = time.perf_counter()
        barrier.wait()
        results = [future.result() for future in futures]
        elapsed = time.perf_counter() - started_at

    durations: list[float] = []
    errors: Counter[str] = Counter()
    for times, failed in results:
        durations.extend(times)
        errors.update(failed)
    return durations, errors, elapsed


def run_stability_workload(
    host: str,
    port: int,
    concurrency: int,
    duration_seconds: float,
    payload_bytes: int,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    payload = make_sized_payload(b"frp-perf-payload", payload_bytes)

    def echo() -> None:
        response = run_echo_request(host, port, payload, timeout_seconds)
        if response != payload:
            raise RuntimeError(f"echo mismatch: sent={len(payload)} received={len(response)}")

    latencies, errors, elapsed_seconds = measure_requests(
        echo, concurrency, timeout_seconds, processes, duration_seconds,
    )
    success = len(latencies)
    failures = sum(errors.values())
    attempts = success + failures
    return {
        "workload": "stability",
        "concurrency": concurrency,
        "duration_seconds": elapsed_seconds,
        "target_duration_seconds": duration_seconds,
        "payload_bytes": payload_bytes,
        "attempts": attempts,
        "success": success,
        "failures": failures,
        "success_rate": (success / attempts) if attempts else 0.0,
        "requests_per_second": (success / elapsed_seconds) if elapsed_seconds > 0 else 0.0,
        "latency_ms": summarize_latencies(latencies),
        "errors": dict(errors.most_common(10)),
    }


def build_skipped_stability_workload(args: argparse.Namespace) -> dict[str, object]:
    return {
        "workload": "stability",
        "skipped": True,
        "concurrency": args.stability_concurrency,
        "duration_seconds": 0.0,
        "target_duration_seconds": args.stability_duration,
        "payload_bytes": args.stability_payload_bytes,
        "attempts": 0,
        "success": 0,
        "failures": 0,
        "success_rate": 0.0,
        "requests_per_second": 0.0,
        "latency_ms": summarize_latencies([]),
        "errors": {},
    }


def run_transfer_workload(
    workload_name: str,
    host: str,
    port: int,
    concurrency: int,
    bytes_per_connection: int,
    transfer_pattern: TransferPattern,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    request = {
        "upload": run_upload_request,
        "upload_symmetric": run_sink_request,
        "download": run_download_request,
        "download_symmetric": run_download_request,
    }[workload_name]

    def transfer() -> None:
        request(host, port, bytes_per_connection, transfer_pattern, timeout_seconds)

    durations, errors, elapsed_seconds = measure_requests(transfer, concurrency, timeout_seconds, processes)
    success = len(durations)
    transferred_bytes = success * bytes_per_connection
    throughput_bps = (transferred_bytes / elapsed_seconds) if elapsed_seconds > 0 else 0.0
    failures = concurrency - success
    return {
        "workload": workload_name,
        "concurrency": concurrency,
        "bytes_per_connection": bytes_per_connection,
        "connections": concurrency,
        "success": success,
        "failures": failures,
        "success_rate": (success / concurrency) if concurrency else 0.0,
        "total_payload_bytes": transferred_bytes,
        "wall_seconds": elapsed_seconds,
        "throughput_bytes_per_second": throughput_bps,
        "throughput_mbps": throughput_bps * 8 / 1_000_000,
        "connection_seconds": summarize_transfer_durations(durations),
        "errors": dict(errors.most_common(10)),
    }


def run_echo_request(host: str, port: int, payload: bytes, timeout_seconds: float) -> bytes:
    with socket.create_connection((host, port), timeout=timeout_seconds) as conn:
        conn.settimeout(timeout_seconds)
        conn.sendall(f"ECHO {len(payload)}\n".encode("ascii"))
        conn.sendall(payload)
        return read_exact(conn, len(payload))


def run_upload_request(
    host: str,
    port: int,
    byte_count: int,
    transfer_pattern: TransferPattern,
    timeout_seconds: float,
) -> None:
    with socket.create_connection((host, port), timeout=timeout_seconds) as conn:
        conn.settimeout(timeout_seconds)
        conn.sendall(f"UPLOAD {byte_count}\n".encode("ascii"))
        send_patterned_payload(conn, byte_count, b"u", transfer_pattern)
        acknowledgement = read_line(conn, LINE_LIMIT_BYTES)
        expected = f"OK {byte_count}\n".encode("ascii")
        if acknowledgement != expected:
            raise RuntimeError(f"unexpected upload acknowledgement: {acknowledgement!r}")


def run_download_request(
    host: str,
    port: int,
    byte_count: int,
    transfer_pattern: TransferPattern,
    timeout_seconds: float,
) -> None:
    with socket.create_connection((host, port), timeout=timeout_seconds) as conn:
        conn.settimeout(timeout_seconds)
        conn.sendall(
            (
                f"DOWNLOAD {byte_count} "
                f"{transfer_pattern.write_chunk_bytes} "
                f"{transfer_pattern.burst_chunks} "
                f"{transfer_pattern.burst_pause_micros}\n"
            ).encode("ascii")
        )
        read_exact_into_sink(conn, byte_count)


def run_sink_request(
    host: str,
    port: int,
    byte_count: int,
    transfer_pattern: TransferPattern,
    timeout_seconds: float,
) -> None:
    with socket.create_connection((host, port), timeout=timeout_seconds) as conn:
        conn.settimeout(timeout_seconds)
        conn.sendall(f"SINK {byte_count}\n".encode("ascii"))
        send_patterned_payload(conn, byte_count, b"s", transfer_pattern)


def send_patterned_payload(
    conn: socket.socket,
    byte_count: int,
    fill_byte: bytes,
    transfer_pattern: TransferPattern,
) -> None:
    payload = fill_byte * min(transfer_pattern.write_chunk_bytes, max(byte_count, 1))
    remaining = byte_count
    sent_chunks = 0
    while remaining > 0:
        chunk = payload if remaining >= len(payload) else payload[:remaining]
        conn.sendall(chunk)
        remaining -= len(chunk)
        sent_chunks = maybe_pause_after_burst(transfer_pattern, sent_chunks, remaining)


def parse_perf_command(command_line: bytes) -> tuple[str, int, TransferPattern]:
    parts = command_line.decode("ascii", errors="strict").strip().split()
    if len(parts) < 2:
        raise ValueError("missing command arguments")

    command = parts[0].upper()
    try:
        byte_count = int(parts[1])
    except ValueError as exc:
        raise ValueError("invalid byte count") from exc
    if byte_count < 0:
        raise ValueError("negative byte count")

    def argument(index: int, default: int, label: str) -> int:
        if index >= len(parts):
            return default
        try:
            return int(parts[index])
        except ValueError as exc:
            raise ValueError(f"invalid {label}") from exc

    pattern = TransferPattern(
        write_chunk_bytes=argument(2, DEFAULT_TRANSFER_WRITE_CHUNK_BYTES, "write chunk bytes"),
        burst_chunks=argument(3, DEFAULT_TRANSFER_WRITE_BURST_CHUNKS, "burst chunks"),
        burst_pause_micros=argument(4, DEFAULT_TRANSFER_WRITE_BURST_PAUSE_MICROS, "burst pause micros"),
    )
    if pattern.write_chunk_bytes <= 0:
        raise ValueError("write chunk bytes must be positive")
    if pattern.burst_chunks < 0:
        raise ValueError("burst chunks must be non-negative")
    if pattern.burst_pause_micros < 0:
        raise ValueError("burst pause micros must be non-negative")

    return command, byte_count, pattern


def maybe_pause_after_burst(
    transfer_pattern: TransferPattern,
    sent_chunks: int,
    remaining_bytes: int,
) -> int:
    if transfer_pattern.burst_chunks <= 0:
        return sent_chunks

    sent_chunks += 1
    if sent_chunks < transfer_pattern.burst_chunks or remaining_bytes <= 0:
        return sent_chunks

    if transfer_pattern.burst_pause_micros > 0:
        time.sleep(transfer_pattern.burst_pause_micros / 1_000_000.0)
    return 0


def read_line(conn: socket.socket, limit: int) -> bytes:
    buffer = bytearray()
    while len(buffer) < limit:
        chunk = conn.recv(1)
        if not chunk:
            break
        buffer.extend(chunk)
        if chunk == b"\n":
            break
    return bytes(buffer)


def read_exact(conn: socket.socket, byte_count: int) -> bytes:
    buffer = bytearray()
    while len(buffer) < byte_count:
        chunk = conn.recv(min(65536, byte_count - len(buffer)))
        if not chunk:
            raise RuntimeError(f"connection closed early after {len(buffer)} of {byte_count} bytes")
        buffer.extend(chunk)
    return bytes(buffer)


def read_exact_into_sink(conn: socket.socket, byte_count: int) -> None:
    remaining = byte_count
    while remaining > 0:
        chunk = conn.recv(min(TRANSFER_CHUNK_BYTES, remaining))
        if not chunk:
            received = byte_count - remaining
            raise RuntimeError(f"connection closed early after {received} of {byte_count} bytes")
        remaining -= len(chunk)


def summarize_latencies(latencies: list[float]) -> dict[str, float | None]:
    if not latencies:
        return {
            "min": None,
            "avg": None,
            "p50": None,
            "p95": None,
            "p99": None,
            "max": None,
        }

    sorted_values = sorted(latencies)
    return {
        "min": seconds_to_ms(sorted_values[0]),
        "avg": seconds_to_ms(sum(sorted_values) / len(sorted_values)),
        "p50": seconds_to_ms(percentile(sorted_values, 50)),
        "p95": seconds_to_ms(percentile(sorted_values, 95)),
        "p99": seconds_to_ms(percentile(sorted_values, 99)),
        "max": seconds_to_ms(sorted_values[-1]),
    }


def summarize_transfer_durations(durations: list[float]) -> dict[str, float | None]:
    if not durations:
        return {
            "min": None,
            "avg": None,
            "p50": None,
            "p95": None,
            "max": None,
        }

    sorted_values = sorted(durations)
    return {
        "min": sorted_values[0],
        "avg": sum(sorted_values) / len(sorted_values),
        "p50": percentile(sorted_values, 50),
        "p95": percentile(sorted_values, 95),
        "max": sorted_values[-1],
    }


def percentile(sorted_values: list[float], rank: float) -> float:
    if not sorted_values:
        raise ValueError("cannot compute percentile for empty data")
    if len(sorted_values) == 1:
        return sorted_values[0]
    position = (len(sorted_values) - 1) * rank / 100.0
    lower_index = int(math.floor(position))
    upper_index = int(math.ceil(position))
    if lower_index == upper_index:
        return sorted_values[lower_index]
    lower = sorted_values[lower_index]
    upper = sorted_values[upper_index]
    weight = position - lower_index
    return lower + (upper - lower) * weight


def seconds_to_ms(seconds: float) -> float:
    return seconds * 1000.0


def normalize_error(exc: Exception) -> str:
    return f"{type(exc).__name__}: {str(exc).strip()}"[:200]

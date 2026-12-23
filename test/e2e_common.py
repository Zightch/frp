from __future__ import annotations

import datetime
import hashlib
import os
import signal
import socket
import sqlite3
import subprocess
import sys
import time
import urllib.request
from contextlib import ExitStack, closing
from dataclasses import dataclass
from pathlib import Path
from typing import IO


@dataclass
class ManagedProcess:
    name: str
    command: list[str]
    cwd: Path
    log_path: Path
    log_handle: IO[str]
    popen: subprocess.Popen[str]


def start_process(
    name: str,
    command: list[str],
    cwd: Path,
    log_path: Path,
    env: dict[str, str] | None = None,
) -> ManagedProcess:
    log_path.parent.mkdir(parents=True, exist_ok=True)
    log_handle = log_path.open("w", encoding="utf-8", buffering=1)
    merged_env = os.environ.copy()
    if env:
        merged_env.update(env)

    creationflags = getattr(subprocess, "CREATE_NEW_PROCESS_GROUP", 0) if os.name == "nt" else 0
    try:
        popen = subprocess.Popen(
            command,
            cwd=str(cwd),
            stdout=log_handle,
            stderr=subprocess.STDOUT,
            text=True,
            env=merged_env,
            creationflags=creationflags,
        )
    except Exception:
        log_handle.close()
        raise

    return ManagedProcess(name, command, cwd, log_path, log_handle, popen)


def ensure_processes_alive(processes: list[ManagedProcess]) -> None:
    for process in processes:
        return_code = process.popen.poll()
        if return_code is not None:
            raise RuntimeError(
                f"{process.name} exited unexpectedly with code {return_code}, log={process.log_path}"
            )


def wait_http_ready(url: str, timeout_seconds: float, processes: list[ManagedProcess]) -> None:
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        ensure_processes_alive(processes)
        try:
            with urllib.request.urlopen(url, timeout=1.0) as response:
                if response.status == 200:
                    return
        except OSError:
            pass
        time.sleep(0.25)
    raise TimeoutError(f"http readiness check timed out: {url}")


TUNNEL_TABLES = frozenset({"proxy_groups", "tunnels"})
RATE_POLICY_TABLES = TUNNEL_TABLES | {"rate_policies", "rate_policy_bindings"}


def wait_sqlite_schema(
    db_path: Path,
    timeout_seconds: float,
    required_tables: frozenset[str] = TUNNEL_TABLES,
) -> None:
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        try:
            if not db_path.exists():
                time.sleep(0.25)
                continue
            with closing(sqlite3.connect(db_path, timeout=1.0)) as conn:
                rows = conn.execute("SELECT name FROM sqlite_master WHERE type = 'table'").fetchall()
        except sqlite3.Error:
            time.sleep(0.25)
            continue

        if required_tables.issubset({str(row[0]) for row in rows}):
            return
        time.sleep(0.25)

    raise TimeoutError(f"sqlite schema was not bootstrapped in time: {db_path}")


def read_log_text(log_path: Path) -> str:
    try:
        return log_path.read_text(encoding="utf-8", errors="replace")
    except OSError:
        return ""


def count_log_occurrences(log_path: Path, needle: str) -> int:
    return read_log_text(log_path).count(needle)


def wait_log_contains(
    log_path: Path, needle: str, timeout_seconds: float, processes: list[ManagedProcess],
) -> None:
    wait_log_count_at_least(log_path, needle, 1, timeout_seconds, processes)


def wait_log_count_at_least(
    log_path: Path,
    needle: str,
    minimum_count: int,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> None:
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        ensure_processes_alive(processes)
        if count_log_occurrences(log_path, needle) >= minimum_count:
            return
        time.sleep(0.25)
    raise TimeoutError(f"log did not contain {needle!r} {minimum_count} times: {log_path}")


def terminate_process(process: ManagedProcess) -> None:
    try:
        if process.popen.poll() is None and os.name == "nt":
            try:
                process.popen.send_signal(signal.CTRL_BREAK_EVENT)
                process.popen.wait(timeout=3.0)
            except (OSError, ValueError, subprocess.TimeoutExpired):
                pass

        if process.popen.poll() is None:
            process.popen.terminate()
            process.popen.wait(timeout=5.0)
    except subprocess.TimeoutExpired:
        process.popen.kill()
        try:
            process.popen.wait(timeout=5.0)
        except subprocess.TimeoutExpired:
            pass
    finally:
        process.log_handle.close()


def dump_process_logs(processes: list[ManagedProcess]) -> None:
    for process in processes:
        print(f"===== {process.name} log: {process.log_path} =====", file=sys.stderr)
        try:
            content = process.log_path.read_text(encoding="utf-8", errors="replace")
        except OSError as exc:
            print(f"<unable to read log: {exc}>", file=sys.stderr)
            continue

        if content:
            print(content, file=sys.stderr, end="" if content.endswith("\n") else "\n")
        else:
            print("<empty>", file=sys.stderr)


@dataclass(frozen=True)
class TokenMaterial:
    token_id: str
    token_secret: str
    token_hash: str
    frpc_token: str


def build_token_material() -> TokenMaterial:
    token_id_bytes = os.urandom(16)
    token_secret_bytes = os.urandom(32)
    token_id = token_id_bytes.hex()
    token_secret = token_secret_bytes.hex()
    token_hash = hashlib.sha256(token_secret_bytes).hexdigest()
    return TokenMaterial(
        token_id=token_id,
        token_secret=token_secret,
        token_hash=token_hash,
        frpc_token=token_id + token_secret,
    )


def timestamp_now() -> str:
    return datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%d %H:%M:%S.%f")


def init_sqlite_db(db_path: Path) -> None:
    db_path.parent.mkdir(parents=True, exist_ok=True)
    with closing(sqlite3.connect(db_path)) as conn:
        conn.execute("PRAGMA busy_timeout = 5000")


@dataclass(frozen=True)
class TimedRoundTrip:
    response: bytes
    elapsed_seconds: float


def make_sized_payload(seed: bytes, size: int) -> bytes:
    if size <= 0:
        raise ValueError("payload size must be positive")
    pattern = seed or b"x"
    return (pattern * ((size + len(pattern) - 1) // len(pattern)))[:size]


def reserve_port_numbers(sock_type: int, count: int) -> list[int]:
    ports = []
    with ExitStack() as sockets:
        for _ in range(count):
            probe = sockets.enter_context(socket.socket(socket.AF_INET, sock_type))
            probe.bind(("127.0.0.1", 0))
            if sock_type == socket.SOCK_STREAM:
                probe.listen(1)
            ports.append(probe.getsockname()[1])
    return ports


def tcp_connectable(host: str, port: int, timeout_seconds: float) -> bool:
    try:
        with socket.create_connection((host, port), timeout=timeout_seconds):
            return True
    except OSError:
        return False


def wait_for_tcp_connection_close(conn: socket.socket, timeout_seconds: float) -> None:
    deadline = time.monotonic() + timeout_seconds
    conn.settimeout(0.25)
    while time.monotonic() < deadline:
        try:
            payload = conn.recv(1)
        except socket.timeout:
            continue
        except OSError:
            return

        if not payload:
            return
        raise RuntimeError(f"tcp hot_reload received unexpected payload while waiting for close: {payload!r}")

    raise TimeoutError("tcp public connection stayed open after hot reload")


def wait_for_tcp_port_close(
    host: str,
    port: int,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> None:
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        ensure_processes_alive(processes)
        if not tcp_connectable(host, port, timeout_seconds=0.25):
            return
        time.sleep(0.25)

    raise TimeoutError(f"tcp public port stayed open after hot reload: {host}:{port}")


def run_public_udp_client(host: str, port: int, payload: bytes, timeout_seconds: float) -> bytes:
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.settimeout(timeout_seconds)
        sock.connect((host, port))
        return run_connected_udp_exchange(sock, payload)


def run_connected_udp_exchange(sock: socket.socket, payload: bytes) -> bytes:
    sent = sock.send(payload)
    if sent != len(payload):
        raise RuntimeError(f"short udp send: {sent}/{len(payload)}")
    return sock.recv(65535)


def expect_no_connected_udp_response(sock: socket.socket, payload: bytes, timeout_seconds: float) -> None:
    sock.settimeout(timeout_seconds)
    sent = sock.send(payload)
    if sent != len(payload):
        raise RuntimeError(f"short udp send while expecting no response: {sent}/{len(payload)}")

    try:
        response = sock.recv(65535)
    except (socket.timeout, OSError):
        return

    raise RuntimeError(f"udp hot_reload unexpectedly received stale response: {response!r}")

from __future__ import annotations

import base64
import hashlib
import json
import os
import re
import socket
import sqlite3
import subprocess
import threading
import time
from contextlib import closing
from dataclasses import dataclass
from pathlib import Path

from e2e_common import (
    ManagedProcess,
    TokenMaterial,
    ensure_processes_alive,
    reserve_port_numbers,
    start_process,
    terminate_process,
    timestamp_now,
    wait_http_ready,
    wait_sqlite_schema,
)


PROCESS_SAMPLE_HISTORY_LIMIT = 512


@dataclass(frozen=True)
class Ports:
    control: int
    management: int
    remote: int
    target: int


@dataclass(frozen=True)
class ProcessSnapshot:
    timestamp: float
    cpu_seconds: float
    rss_bytes: int


class ProcessSampler:
    def __init__(self, processes: dict[str, ManagedProcess], interval_seconds: float) -> None:
        self.processes = processes
        self.interval_seconds = interval_seconds
        self._samples: dict[str, list[ProcessSnapshot]] = {name: [] for name in processes}
        self._stop_event = threading.Event()
        self._thread = threading.Thread(target=self._run, name="process-sampler", daemon=True)
        self._lock = threading.Lock()

    def start(self) -> None:
        self._thread.start()

    def stop(self) -> dict[str, dict[str, float | int | None]]:
        self._stop_event.set()
        self._thread.join(timeout=5.0)
        self._sample_once()
        return self.summary()

    def summary(self) -> dict[str, dict[str, float | int | None]]:
        cpu_count = max(os.cpu_count() or 1, 1)
        summary: dict[str, dict[str, float | int | None]] = {}
        with self._lock:
            for name, samples in self._samples.items():
                if not samples:
                    summary[name] = {
                        "sample_count": 0,
                        "peak_rss_bytes": None,
                        "cpu_percent_avg": None,
                        "cpu_percent_peak": None,
                    }
                    continue

                peak_rss = max(sample.rss_bytes for sample in samples)
                cpu_avg = None
                cpu_peak = None
                if len(samples) >= 2:
                    deltas = []
                    for previous, current in zip(samples, samples[1:]):
                        elapsed = current.timestamp - previous.timestamp
                        if elapsed <= 0:
                            continue
                        cpu_seconds = max(current.cpu_seconds - previous.cpu_seconds, 0.0)
                        deltas.append(cpu_seconds / elapsed / cpu_count * 100.0)
                    if deltas:
                        cpu_avg = sum(deltas) / len(deltas)
                        cpu_peak = max(deltas)

                summary[name] = {
                    "sample_count": len(samples),
                    "peak_rss_bytes": peak_rss,
                    "cpu_percent_avg": cpu_avg,
                    "cpu_percent_peak": cpu_peak,
                }

        return summary

    def samples(self) -> dict[str, list[dict[str, float | int]]]:
        with self._lock:
            return {
                name: [
                    {
                        "timestamp": sample.timestamp,
                        "cpu_seconds": sample.cpu_seconds,
                        "rss_bytes": sample.rss_bytes,
                    }
                    for sample in samples
                ]
                for name, samples in self._samples.items()
            }

    def _run(self) -> None:
        while not self._stop_event.wait(self.interval_seconds):
            self._sample_once()

    def _sample_once(self) -> None:
        for name, process in self.processes.items():
            if process.popen.poll() is not None:
                continue
            snapshot = read_process_snapshot(process.popen.pid)
            if snapshot is None:
                continue
            with self._lock:
                bucket = self._samples[name]
                bucket.append(snapshot)
                if len(bucket) > PROCESS_SAMPLE_HISTORY_LIMIT:
                    del bucket[:-PROCESS_SAMPLE_HISTORY_LIMIT]


def allocate_ports() -> Ports:
    numbers = reserve_port_numbers(socket.SOCK_STREAM, 4)
    return Ports(
        control=numbers[0],
        management=numbers[1],
        remote=numbers[2],
        target=numbers[3],
    )


def write_frps_config(config_path: Path, db_path: Path, ports: Ports, log_level: str) -> None:
    config_path.parent.mkdir(parents=True, exist_ok=True)
    config = {
        "control_listen_addr": f"127.0.0.1:{ports.control}",
        "management_listen_addr": f"127.0.0.1:{ports.management}",
        "database": {
            "type": "sqlite",
            "path": "./" + db_path.name,
        },
        "log": {
            "level": log_level,
            "format": "text",
        },
    }
    config_path.write_text(json.dumps(config, indent=2), encoding="utf-8")


def seed_runtime_data(db_path: Path, token: TokenMaterial, ports: Ports) -> None:
    created_at = timestamp_now()
    with closing(sqlite3.connect(db_path, timeout=5.0)) as conn:
        conn.execute("PRAGMA busy_timeout = 5000")
        cursor = conn.execute(
            """
            INSERT INTO proxy_groups (
                name,
                client_id,
                client_secret_hash,
                effective_ip,
                enabled,
                created_at,
                updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?)
            """,
            (
                "perf-group",
                token.token_id,
                token.token_hash,
                "0.0.0.0",
                1,
                created_at,
                created_at,
            ),
        )
        group_id = cursor.lastrowid
        if group_id is None:
            raise RuntimeError("failed to insert proxy_groups row")

        conn.execute(
            """
            INSERT INTO tunnels (
                group_id,
                name,
                protocol,
                remote_type,
                remote_start,
                remote_end,
                local_host,
                local_start,
                local_end,
                enabled,
                created_at,
                updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            (
                int(group_id),
                "perf-tcp",
                "tcp",
                "single",
                ports.remote,
                ports.remote,
                "127.0.0.1",
                ports.target,
                ports.target,
                1,
                created_at,
                created_at,
            ),
        )
        conn.commit()


def compute_crt_hash(pem_text: str) -> str:
    blocks = re.findall(r"-----BEGIN CERTIFICATE-----.*?-----END CERTIFICATE-----", pem_text, re.S)
    if not blocks:
        raise RuntimeError("certificate PEM contains no certificate block")
    digest = hashlib.sha256()
    for block in blocks:
        body = "".join(line for line in block.splitlines() if not line.startswith("-----"))
        digest.update(base64.b64decode(body))
    return digest.hexdigest()


def bootstrap_schema(frps: Path, output_dir: Path, db_path: Path, management_port: int, timeout: float) -> None:
    process = start_process("frps-bootstrap", [str(frps)], output_dir, output_dir / "frps-bootstrap.log")
    try:
        wait_http_ready(f"http://127.0.0.1:{management_port}/readyz", timeout, [process])
        wait_sqlite_schema(db_path, min(timeout, 15.0))
    finally:
        terminate_process(process)


def seed_entry_certificate(db_path: Path, cert_path: Path, key_path: Path, usage_type: str) -> None:
    crt = cert_path.read_text(encoding="utf-8")
    key = key_path.read_text(encoding="utf-8")
    crt_hash = compute_crt_hash(crt)
    created_at = timestamp_now()

    with closing(sqlite3.connect(db_path, timeout=5.0)) as conn:
        conn.execute("PRAGMA busy_timeout = 5000")
        cursor = conn.execute(
            """
            INSERT INTO certificate_assets (
                name,
                remark,
                source,
                asset_type,
                format_type,
                crt,
                crt_hash,
                key,
                created_at,
                updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            (
                "e2e-entry-cert",
                "e2e tls benchmark",
                "upload",
                "certificate",
                "pem",
                crt,
                crt_hash,
                key,
                created_at,
                created_at,
            ),
        )
        asset_id = cursor.lastrowid
        if asset_id is None:
            raise RuntimeError("failed to insert certificate_assets row")

        conn.execute(
            """
            INSERT INTO certificate_asset_usages (
                usage_type,
                asset_id,
                created_at,
                updated_at
            ) VALUES (?, ?, ?, ?)
            """,
            (usage_type, int(asset_id), created_at, created_at),
        )
        conn.commit()


def wait_tcp_ready(host: str, port: int, timeout_seconds: float, processes: list[ManagedProcess]) -> None:
    deadline = time.time() + timeout_seconds
    while time.time() < deadline:
        ensure_processes_alive(processes)
        try:
            with socket.create_connection((host, port), timeout=1.0):
                return
        except OSError:
            time.sleep(0.1)
    raise TimeoutError(f"tcp readiness check timed out: {host}:{port}")


def read_process_snapshot(pid: int) -> ProcessSnapshot | None:
    if os.name == "nt":
        return read_windows_process_snapshot(pid)
    if os.name == "posix":
        return read_procfs_process_snapshot(pid)
    return None


def read_windows_process_snapshot(pid: int) -> ProcessSnapshot | None:
    script = (
        "$ErrorActionPreference='Stop'; "
        f"$p=Get-Process -Id {pid}; "
        "[pscustomobject]@{CPU=$p.CPU;WorkingSet64=$p.WorkingSet64}"
        " | ConvertTo-Json -Compress"
    )
    result = subprocess.run(
        ["powershell", "-NoProfile", "-Command", script],
        capture_output=True,
        text=True,
        check=False,
    )
    if result.returncode != 0 or not result.stdout.strip():
        return None

    payload = json.loads(result.stdout)
    cpu_seconds = float(payload.get("CPU") or 0.0)
    rss_bytes = int(payload.get("WorkingSet64") or 0)
    return ProcessSnapshot(timestamp=time.time(), cpu_seconds=cpu_seconds, rss_bytes=rss_bytes)


def read_procfs_process_snapshot(pid: int) -> ProcessSnapshot | None:
    stat_path = Path(f"/proc/{pid}/stat")
    status_path = Path(f"/proc/{pid}/status")
    if not stat_path.exists():
        return None

    try:
        stat_text = stat_path.read_text(encoding="utf-8")
        status_text = status_path.read_text(encoding="utf-8")
    except OSError:
        return None

    right_paren = stat_text.rfind(")")
    if right_paren == -1:
        return None
    fields = stat_text[right_paren + 2 :].split()
    if len(fields) < 22:
        return None

    clock_ticks = os.sysconf(os.sysconf_names["SC_CLK_TCK"])
    utime = int(fields[11])
    stime = int(fields[12])
    cpu_seconds = (utime + stime) / clock_ticks

    rss_bytes = 0
    for line in status_text.splitlines():
        if line.startswith("VmRSS:"):
            parts = line.split()
            if len(parts) >= 2:
                rss_bytes = int(parts[1]) * 1024
            break

    return ProcessSnapshot(timestamp=time.time(), cpu_seconds=cpu_seconds, rss_bytes=rss_bytes)


def cleanup(processes: list[ManagedProcess]) -> None:
    for process in reversed(processes):
        terminate_process(process)

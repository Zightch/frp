from __future__ import annotations

import socket
import sqlite3
from contextlib import closing
from dataclasses import dataclass
from pathlib import Path

from e2e_common import TokenMaterial, reserve_port_numbers, timestamp_now


@dataclass(frozen=True)
class Ports:
    control: int
    management: int
    remote: int
    echo: int
    reloaded_remote: int
    reloaded_echo: int


def allocate_ports(protocol: str) -> Ports:
    if protocol == "tcp":
        return Ports(*reserve_port_numbers(socket.SOCK_STREAM, 6))
    return Ports(*reserve_port_numbers(socket.SOCK_STREAM, 2), *reserve_port_numbers(socket.SOCK_DGRAM, 4))


def seed_runtime_data(db_path: Path, token: TokenMaterial, ports: Ports, scenario: str, protocol: str) -> None:
    now = timestamp_now()
    name = f"e2e-{protocol}"
    tunnels = [(name, ports.remote, ports.echo)]
    if scenario in ("rate_limit_independent", "rate_limit_shared"):
        tunnels.append((name + "-b", ports.reloaded_remote, ports.reloaded_echo))

    with closing(sqlite3.connect(db_path, timeout=5.0)) as conn, conn:
        cursor = conn.execute(
            """
            INSERT INTO proxy_groups (
                name, client_id, client_secret_hash, effective_ip, enabled, created_at, updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?)
            """,
            ("e2e-group", token.token_id, token.token_hash, "0.0.0.0", scenario != "disabled_group", now, now),
        )
        group_id = cursor.lastrowid
        if group_id is None:
            raise RuntimeError("failed to insert proxy_groups row")
        for tunnel, remote, local in tunnels:
            conn.execute(
                """
                INSERT INTO tunnels (
                    group_id, name, protocol, remote_type, remote_start, remote_end,
                    local_host, local_start, local_end, enabled, created_at, updated_at
                ) VALUES (?, ?, ?, 'single', ?, ?, '127.0.0.1', ?, ?, ?, ?, ?)
                """,
                (group_id, tunnel, protocol, remote, remote, local, local, scenario != "disabled_tunnel", now, now),
            )

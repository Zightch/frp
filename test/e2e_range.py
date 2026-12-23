from __future__ import annotations

import random
import socket
import sqlite3
from contextlib import ExitStack, closing
from dataclasses import dataclass
from itertools import chain
from pathlib import Path

from e2e_common import TokenMaterial, reserve_port_numbers, timestamp_now


RANGE_SIZE = 2


@dataclass(frozen=True)
class Ports:
    control: int
    management: int
    remote_single: int
    remote_range_start: int
    reloaded_remote_range_start: int
    local_single: int
    local_range_start: int
    reloaded_local_range_start: int

    def backends(self, hot_reload: bool) -> list[tuple[str, int]]:
        targets = [("single", self.local_single)]
        targets.extend((f"range-{i}", port) for i, port in enumerate(self.local_range_ports))
        if hot_reload:
            targets.extend((f"reload-range-{i}", port) for i, port in enumerate(self.reloaded_local_range_ports))
        return targets

    @property
    def remote_range_end(self) -> int:
        return self.remote_range_start + RANGE_SIZE - 1

    @property
    def local_range_end(self) -> int:
        return self.local_range_start + RANGE_SIZE - 1

    @property
    def remote_range_ports(self) -> list[int]:
        return [self.remote_range_start + offset for offset in range(RANGE_SIZE)]

    @property
    def local_range_ports(self) -> list[int]:
        return [self.local_range_start + offset for offset in range(RANGE_SIZE)]

    @property
    def reloaded_remote_range_end(self) -> int:
        return self.reloaded_remote_range_start + RANGE_SIZE - 1

    @property
    def reloaded_local_range_end(self) -> int:
        return self.reloaded_local_range_start + RANGE_SIZE - 1

    @property
    def reloaded_remote_range_ports(self) -> list[int]:
        return [self.reloaded_remote_range_start + offset for offset in range(RANGE_SIZE)]

    @property
    def reloaded_local_range_ports(self) -> list[int]:
        return [self.reloaded_local_range_start + offset for offset in range(RANGE_SIZE)]


def format_ports(ports: Ports) -> str:
    return (
        f"control_port={ports.control} "
        f"management_port={ports.management} "
        f"remote_single_port={ports.remote_single} "
        f"remote_range={ports.remote_range_start}-{ports.remote_range_end} "
        f"local_single_port={ports.local_single} "
        f"local_range={ports.local_range_start}-{ports.local_range_end}"
    )


def allocate_ports(protocol: str) -> Ports:
    sock_type = {"tcp": socket.SOCK_STREAM, "udp": socket.SOCK_DGRAM}[protocol]
    control, management = reserve_port_numbers(socket.SOCK_STREAM, 2)
    excluded = {control, management} if protocol == "tcp" else set()

    def allocate(size: int) -> int:
        # Start below the usual ephemeral range so /readyz and work dials
        # do not consume a not-yet-bound port in a contiguous block.
        seed = random.randrange(10000, 30000)
        stop = 65536 - size + 1
        for start in chain(range(seed, stop), range(1024, min(stop, seed))):
            ports = range(start, start + size)
            if not excluded.isdisjoint(ports):
                continue
            with ExitStack() as sockets:
                try:
                    for port in ports:
                        probe = sockets.enter_context(socket.socket(socket.AF_INET, sock_type))
                        probe.bind(("127.0.0.1", port))
                        if sock_type == socket.SOCK_STREAM:
                            probe.listen(1)
                except OSError:
                    continue
                excluded.update(ports)
                return start
        raise RuntimeError(f"failed to allocate contiguous {protocol} port range of size {size}")

    # Shift by one during reload so the two remote ranges share a port.
    remote = allocate(RANGE_SIZE + 1)
    return Ports(
        control=control,
        management=management,
        remote_single=allocate(1),
        remote_range_start=remote,
        reloaded_remote_range_start=remote + 1,
        local_single=allocate(1),
        local_range_start=allocate(RANGE_SIZE),
        reloaded_local_range_start=allocate(RANGE_SIZE),
    )


def seed_runtime_data(db_path: Path, token: TokenMaterial, ports: Ports, protocol: str) -> None:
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
                "e2e-group",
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

        conn.executemany(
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
            [
                (
                    int(group_id),
                    f"e2e-{protocol}-single",
                    protocol,
                    "single",
                    ports.remote_single,
                    ports.remote_single,
                    "127.0.0.1",
                    ports.local_single,
                    ports.local_single,
                    1,
                    created_at,
                    created_at,
                ),
                (
                    int(group_id),
                    f"e2e-{protocol}-range",
                    protocol,
                    "range",
                    ports.remote_range_start,
                    ports.remote_range_end,
                    "127.0.0.1",
                    ports.local_range_start,
                    ports.local_range_end,
                    1,
                    created_at,
                    created_at,
                ),
            ],
        )
        conn.commit()

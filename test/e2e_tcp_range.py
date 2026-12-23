#!/usr/bin/env python3
from __future__ import annotations

import argparse
import datetime
import json
import shutil
import socket
import sys
import threading
import time
from dataclasses import dataclass
from pathlib import Path
from socketserver import BaseRequestHandler, ThreadingMixIn, TCPServer

from e2e_common import (
    ManagedProcess,
    build_token_material,
    count_log_occurrences,
    dump_process_logs,
    init_sqlite_db,
    read_log_text,
    start_process,
    terminate_process,
    wait_for_tcp_connection_close,
    wait_for_tcp_port_close,
    wait_http_ready,
    wait_log_contains,
    wait_log_count_at_least,
    wait_sqlite_schema,
)
from e2e_management import (
    assert_tunnel_mapping,
    load_tunnel_record,
    login_management_session,
    patch_range_tunnel_via_management,
)
from e2e_range import Ports, allocate_ports, format_ports, seed_runtime_data
from e2e_workspace import (
    RuntimePaths,
    build_or_copy_binary,
    build_runtime_paths,
    prepare_output_dirs,
    resolve_webui_dist,
    write_config_file,
)


DEFAULT_TIMEOUT_SECONDS = 30.0
SCHEMA_TIMEOUT_SECONDS = 15.0
SUPPORTED_SCENARIOS = ("happy_path", "hot_reload")
MANAGEMENT_SECRET = "frp-tcp-range-e2e-management-secret"


@dataclass
class RecordedTCPServerHandle:
    name: str
    response_prefix: bytes
    server: "RecordedTCPServer"
    thread: threading.Thread

    def snapshot(self) -> tuple[list[bytes], list[str]]:
        with self.server.lock:
            return list(self.server.received_payloads), list(self.server.client_addrs)


class RecordedTCPServer(ThreadingMixIn, TCPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self, server_address: tuple[str, int], handler_class: type[BaseRequestHandler], response_prefix: bytes):
        self.response_prefix = response_prefix
        self.lock = threading.Lock()
        self.received_payloads: list[bytes] = []
        self.client_addrs: list[str] = []
        super().__init__(server_address, handler_class)


class RecordedTCPRequestHandler(BaseRequestHandler):
    def handle(self) -> None:
        server = self.server
        if not isinstance(server, RecordedTCPServer):
            return

        try:
            payload = self.request.recv(65535)
        except OSError:
            return
        if not payload:
            return

        client_ip, client_port = self.client_address
        with server.lock:
            server.received_payloads.append(payload)
            server.client_addrs.append(f"{client_ip}:{client_port}")

        response = server.response_prefix + payload
        try:
            self.request.sendall(response)
        except OSError:
            return


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description=(
            "Run a minimal TCP range e2e test against local frps/frpc with Python public "
            "clients and Python local TCP servers."
        ),
    )
    parser.add_argument(
        "--frps-bin",
        help="Existing frps binary path. If omitted, build one into the output directory.",
    )
    parser.add_argument(
        "--frpc-bin",
        help="Existing frpc binary path. If omitted, build one into the output directory.",
    )
    parser.add_argument(
        "--webui-dist",
        help="Existing built webui dist directory. If omitted, reuse frps/webui/dist or build it.",
    )
    parser.add_argument(
        "--output-dir",
        help="New or empty directory used for sqlite data, built binaries, logs, and result.json.",
    )
    parser.add_argument(
        "--payload-prefix",
        default="frp-tcp-range-e2e",
        help="Prefix used to derive the single and range verification payloads.",
    )
    parser.add_argument(
        "--scenario",
        default="happy_path",
        choices=SUPPORTED_SCENARIOS,
        help="TCP range e2e scenario to run. Default: happy_path.",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=DEFAULT_TIMEOUT_SECONDS,
        help=f"Timeout in seconds for readiness checks and tcp round-trips. Default: {DEFAULT_TIMEOUT_SECONDS}.",
    )
    parser.add_argument(
        "--frps-log-level",
        default="info",
        choices=("debug", "info", "warn", "error"),
        help="frps log level written into the generated config file.",
    )
    parser.add_argument(
        "--frpc-log-level",
        default="info",
        choices=("debug", "info", "warn", "error"),
        help="FRPC_LOG_LEVEL passed to the frpc process.",
    )
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    script_path = Path(__file__).resolve()
    repo_root = script_path.parent.parent
    if not (repo_root / "frps").is_dir() or not (repo_root / "frpc").is_dir():
        print(f"[FAIL] could not locate frps/frpc from script path: {script_path}", file=sys.stderr)
        return 1

    validate_args(args)
    output_dir = resolve_output_dir(args, repo_root)
    paths = build_runtime_paths(output_dir)

    stage = "prepare output workspace"
    processes: list[ManagedProcess] = []
    local_servers: list[RecordedTCPServerHandle] = []
    ports: Ports | None = None

    try:
        print(f"[info] scenario={args.scenario}")
        print(f"[stage] {stage}")
        prepare_output_dirs(paths.output_dir)

        stage = "build or resolve binaries"
        print(f"[stage] {stage}")
        build_or_copy_binary(args.frps_bin, repo_root / "frps", "frps", paths.frps_bin_path)
        build_or_copy_binary(args.frpc_bin, repo_root / "frpc", "frpc", paths.frpc_bin_path)

        stage = "build or resolve webui dist"
        print(f"[stage] {stage}")
        shutil.copytree(resolve_webui_dist(args, repo_root), paths.webui_dist_dir)

        stage = "allocate ports and token"
        print(f"[stage] {stage}")
        ports = allocate_ports("tcp")
        token = build_token_material()

        stage = "write frps config and init sqlite"
        print(f"[stage] {stage}")
        init_sqlite_db(paths.db_path)
        write_config_file(paths.config_path, ports.control, ports.management, args.frps_log_level)

        stage = "start local tcp servers"
        print(f"[stage] {stage}")
        for name, port in ports.backends(args.scenario == "hot_reload"):
            handle = start_recorded_tcp_server(name, "127.0.0.1", port, f"{name}:".encode("ascii"))
            local_servers.append(handle)

        stage = "start frps"
        print(f"[stage] {stage}")
        frps_process = start_process(
            name="frps",
            command=[str(paths.frps_bin_path)],
            cwd=paths.workspace_dir,
            log_path=paths.frps_log_path,
        )
        processes.append(frps_process)

        stage = "wait for frps management api and schema bootstrap"
        print(f"[stage] {stage}")
        wait_http_ready(f"http://127.0.0.1:{ports.management}/readyz", args.timeout, processes)
        wait_sqlite_schema(paths.db_path, min(args.timeout, SCHEMA_TIMEOUT_SECONDS))
        wait_log_contains(paths.frps_log_path, "frpc control listener ready", args.timeout, processes)

        stage = "seed tcp single and range tunnels"
        print(f"[stage] {stage}")
        seed_runtime_data(paths.db_path, token, ports, "tcp")

        stage = "start frpc"
        print(f"[stage] {stage}")
        frpc_process = start_process(
            name="frpc",
            command=[
                str(paths.frpc_bin_path),
                "--server",
                f"127.0.0.1:{ports.control}",
                "--key",
                token.frpc_token,
            ],
            cwd=repo_root / "frpc",
            log_path=paths.frpc_log_path,
            env={"FRPC_LOG_LEVEL": args.frpc_log_level},
        )
        processes.append(frpc_process)

        stage = "wait for tcp single and range listeners"
        print(f"[stage] {stage}")
        wait_log_contains(paths.frps_log_path, "frpc control login succeeded", args.timeout, processes)
        wait_log_contains(paths.frps_log_path, "config acknowledged", args.timeout, processes)
        wait_log_contains(paths.frpc_log_path, "登录成功", args.timeout, processes)
        wait_log_contains(paths.frpc_log_path, "领取配置", args.timeout, processes)
        wait_log_count_at_least(paths.frps_log_path, "tcp tunnel listener ready", 2, args.timeout, processes)

        stage = "run tcp range scenario"
        print(f"[stage] {stage}")
        verification = run_verification_round(paths, ports, local_servers, args.payload_prefix, args.timeout)
        if args.scenario == "hot_reload":
            stage = "run tcp range hot reload verification"
            print(f"[stage] {stage}")
            hot_reload_summary = run_hot_reload_scenario(
                paths,
                ports,
                local_servers,
                args.payload_prefix,
                args.timeout,
                processes,
            )
            verification.update(hot_reload_summary)

        result = {
            "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
            "output_dir": str(paths.output_dir),
            "workspace_dir": str(paths.workspace_dir),
            "db_path": str(paths.db_path),
            "frps_log_path": str(paths.frps_log_path),
            "frpc_log_path": str(paths.frpc_log_path),
            "control_addr": f"127.0.0.1:{ports.control}",
            "management_url": f"http://127.0.0.1:{ports.management}",
            "scenario": args.scenario,
            "remote_single_addr": f"127.0.0.1:{ports.remote_single}",
            "remote_range_addrs": [f"127.0.0.1:{port}" for port in ports.remote_range_ports],
            "reloaded_remote_range_addrs": [f"127.0.0.1:{port}" for port in ports.reloaded_remote_range_ports],
            "local_single_addr": f"127.0.0.1:{ports.local_single}",
            "local_range_addrs": [f"127.0.0.1:{port}" for port in ports.local_range_ports],
            "reloaded_local_range_addrs": [f"127.0.0.1:{port}" for port in ports.reloaded_local_range_ports],
            "verified_steps": [
                "frps direct startup from workspace/data/config.json",
                "frps/frpc real process startup",
                "sqlite seed for one tcp single tunnel and one tcp range tunnel",
                "python local tcp servers for single and two range targets",
                "single-port tcp path still reaches the single local target",
                "same tcp range tunnel reaches two different local ports by remotePort offset",
            ]
            + verification.pop("verified_steps", []),
        }
        result.update(verification)
        paths.result_json_path.write_text(json.dumps(result, indent=2), encoding="utf-8")

        print(f"[ok] tcp range {args.scenario} succeeded")
        print(f"[info] output_dir={paths.output_dir}")
        print(f"[info] result_json={paths.result_json_path}")
        print(f"[info] frps_log={paths.frps_log_path}")
        print(f"[info] frpc_log={paths.frpc_log_path}")
        print(f"[info] {format_ports(ports)}")
        return 0
    except Exception as exc:
        print(f"[FAIL] stage={stage}: {exc}", file=sys.stderr)
        print(f"[FAIL] output_dir={paths.output_dir}", file=sys.stderr)
        if ports is not None:
            print(f"[FAIL] {format_ports(ports)}", file=sys.stderr)
        dump_process_logs(processes)
        return 1
    finally:
        for handle in local_servers:
            stop_recorded_tcp_server(handle)
        for process in reversed(processes):
            terminate_process(process)


def validate_args(args: argparse.Namespace) -> None:
    if args.timeout <= 0:
        raise ValueError("--timeout must be positive")


def resolve_output_dir(args: argparse.Namespace, repo_root: Path) -> Path:
    if args.output_dir:
        return Path(args.output_dir).resolve()
    timestamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S-%f")
    return (repo_root / "test" / "tmp" / f"tcp-range-e2e-{timestamp}").resolve()


def start_recorded_tcp_server(name: str, host: str, port: int, response_prefix: bytes) -> RecordedTCPServerHandle:
    server = RecordedTCPServer((host, port), RecordedTCPRequestHandler, response_prefix)
    thread = threading.Thread(target=server.serve_forever, name=f"{name}-tcp-server", daemon=True)
    thread.start()
    return RecordedTCPServerHandle(
        name=name,
        response_prefix=response_prefix,
        server=server,
        thread=thread,
    )


def stop_recorded_tcp_server(handle: RecordedTCPServerHandle) -> None:
    handle.server.shutdown()
    handle.server.server_close()
    handle.thread.join(timeout=5.0)


def run_verification_round(
    paths: RuntimePaths,
    ports: Ports,
    local_servers: list[RecordedTCPServerHandle],
    payload_prefix: str,
    timeout_seconds: float,
) -> dict[str, object]:
    handles_by_name = {handle.name: handle for handle in local_servers}
    single_payload = f"{payload_prefix}-single".encode("utf-8")
    range_payloads = [
        f"{payload_prefix}-range-0".encode("utf-8"),
        f"{payload_prefix}-range-1".encode("utf-8"),
    ]

    single_response = run_external_client(
        "127.0.0.1",
        ports.remote_single,
        single_payload,
        handles_by_name["single"].response_prefix,
        timeout_seconds,
    )
    expected_single = handles_by_name["single"].response_prefix + single_payload
    if single_response != expected_single:
        raise RuntimeError(f"single tcp response mismatch: sent {single_payload!r}, received {single_response!r}")
    wait_for_server_payload(handles_by_name["single"], single_payload, timeout_seconds)

    range_responses: list[str] = []
    for index, payload in enumerate(range_payloads):
        handle = handles_by_name[f"range-{index}"]
        remote_port = ports.remote_range_start + index
        response = run_external_client("127.0.0.1", remote_port, payload, handle.response_prefix, timeout_seconds)
        expected = handle.response_prefix + payload
        if response != expected:
            raise RuntimeError(
                f"range tcp response mismatch for remote port {remote_port}: sent {payload!r}, received {response!r}"
            )
        wait_for_server_payload(handle, payload, timeout_seconds)
        range_responses.append(response.decode("utf-8", errors="replace"))

    single_received, single_clients = handles_by_name["single"].snapshot()
    range0_received, range0_clients = handles_by_name["range-0"].snapshot()
    range1_received, range1_clients = handles_by_name["range-1"].snapshot()

    ensure_exact_server_payloads(handles_by_name["single"], [single_payload])
    ensure_exact_server_payloads(handles_by_name["range-0"], [range_payloads[0]])
    ensure_exact_server_payloads(handles_by_name["range-1"], [range_payloads[1]])

    frps_log = read_log_text(paths.frps_log_path)
    if f"remote_port={ports.remote_single}" not in frps_log:
        raise RuntimeError(f"frps log did not record tcp listener startup for remote_port={ports.remote_single}")
    if f"remote_port_start={ports.remote_range_start}" not in frps_log or f"remote_port_end={ports.remote_range_end}" not in frps_log:
        raise RuntimeError(
            "frps log did not record tcp range listener startup for "
            f"remote_port_start={ports.remote_range_start} remote_port_end={ports.remote_range_end}"
        )

    return {
        "verified_steps": [],
        "single_payload_utf8": single_payload.decode("utf-8", errors="replace"),
        "single_response_utf8": single_response.decode("utf-8", errors="replace"),
        "range_payloads_utf8": [payload.decode("utf-8", errors="replace") for payload in range_payloads],
        "range_responses_utf8": range_responses,
        "single_server_received_count": len(single_received),
        "range_server_received_counts": [len(range0_received), len(range1_received)],
        "single_server_client_addrs": single_clients,
        "range_server_client_addrs": [range0_clients, range1_clients],
    }


def run_external_client(
    host: str,
    port: int,
    payload: bytes,
    response_prefix: bytes,
    timeout_seconds: float,
) -> bytes:
    with socket.create_connection((host, port), timeout=timeout_seconds) as conn:
        conn.settimeout(timeout_seconds)
        return run_external_client_exchange(conn, payload, response_prefix)


def run_external_client_exchange(conn: socket.socket, payload: bytes, response_prefix: bytes) -> bytes:
    expected_length = len(response_prefix) + len(payload)
    response = bytearray()
    conn.sendall(payload)
    while len(response) < expected_length:
        chunk = conn.recv(65535)
        if not chunk:
            break
        response.extend(chunk)
    return bytes(response)


def wait_for_server_payload(handle: RecordedTCPServerHandle, payload: bytes, timeout_seconds: float) -> None:
    deadline = time.time() + timeout_seconds
    while time.time() < deadline:
        received_payloads, _ = handle.snapshot()
        if payload in received_payloads:
            return
        time.sleep(0.05)

    raise TimeoutError(f"local tcp server {handle.name} did not observe payload in time: {payload!r}")


def ensure_exact_server_payloads(handle: RecordedTCPServerHandle, expected_payloads: list[bytes]) -> None:
    received_payloads, _ = handle.snapshot()
    if received_payloads != expected_payloads:
        raise RuntimeError(
            f"local tcp server {handle.name} observed payloads {received_payloads!r}, expected {expected_payloads!r}"
        )


def run_hot_reload_scenario(
    paths: RuntimePaths,
    ports: Ports,
    local_servers: list[RecordedTCPServerHandle],
    payload_prefix: str,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    handles_by_name = {handle.name: handle for handle in local_servers}
    single_handle = handles_by_name["single"]
    old_range0_handle = handles_by_name["range-0"]
    old_range1_handle = handles_by_name["range-1"]
    reload_range0_handle = handles_by_name["reload-range-0"]
    reload_range1_handle = handles_by_name["reload-range-1"]

    wait_log_count_at_least(paths.frps_log_path, "config acknowledged", 1, timeout_seconds, processes)
    wait_log_count_at_least(paths.frpc_log_path, "领取配置", 1, timeout_seconds, processes)
    wait_log_count_at_least(paths.frps_log_path, "tcp tunnel listener ready", 2, timeout_seconds, processes)

    initial_ack_count = count_log_occurrences(paths.frps_log_path, "config acknowledged")
    initial_apply_count = count_log_occurrences(paths.frpc_log_path, "领取配置")
    initial_listener_count = count_log_occurrences(paths.frps_log_path, "tcp tunnel listener ready")

    removed_payload = f"{payload_prefix}-range-reload-before-removed".encode("utf-8")
    shared_payload = f"{payload_prefix}-range-reload-before-shared".encode("utf-8")
    single_after_payload = f"{payload_prefix}-single-after-reload".encode("utf-8")
    shared_after_payload = f"{payload_prefix}-range-reload-after-shared".encode("utf-8")
    added_after_payload = f"{payload_prefix}-range-reload-after-added".encode("utf-8")

    removed_connection = socket.create_connection(("127.0.0.1", ports.remote_range_start), timeout=timeout_seconds)
    shared_connection = socket.create_connection(
        ("127.0.0.1", ports.remote_range_start + 1),
        timeout=timeout_seconds,
    )
    try:
        removed_connection.settimeout(timeout_seconds)
        shared_connection.settimeout(timeout_seconds)

        removed_response = run_external_client_exchange(
            removed_connection,
            removed_payload,
            old_range0_handle.response_prefix,
        )
        expected_removed_response = old_range0_handle.response_prefix + removed_payload
        if removed_response != expected_removed_response:
            raise RuntimeError(
                "tcp range hot_reload removed-port response mismatch: "
                f"sent {removed_payload!r}, received {removed_response!r}"
            )
        wait_for_server_payload(old_range0_handle, removed_payload, timeout_seconds)

        shared_response = run_external_client_exchange(
            shared_connection,
            shared_payload,
            old_range1_handle.response_prefix,
        )
        expected_shared_response = old_range1_handle.response_prefix + shared_payload
        if shared_response != expected_shared_response:
            raise RuntimeError(
                "tcp range hot_reload shared-port response mismatch: "
                f"sent {shared_payload!r}, received {shared_response!r}"
            )
        wait_for_server_payload(old_range1_handle, shared_payload, timeout_seconds)

        old_range0_count = len(old_range0_handle.snapshot()[0])
        old_range1_count = len(old_range1_handle.snapshot()[0])

        base_url = f"http://127.0.0.1:{ports.management}"
        opener = login_management_session(base_url, MANAGEMENT_SECRET)
        tunnel_id, group_id = load_tunnel_record(paths.db_path, "e2e-tcp-range")
        patch_range_tunnel_via_management(
            opener,
            base_url,
            tunnel_id,
            group_id,
            "e2e-tcp-range",
            "tcp",
            ports.reloaded_remote_range_start,
            ports.reloaded_remote_range_end,
            ports.reloaded_local_range_start,
            ports.reloaded_local_range_end,
        )
        assert_tunnel_mapping(
            paths.db_path,
            "e2e-tcp-range",
            ports.reloaded_remote_range_start,
            ports.reloaded_remote_range_end,
            ports.reloaded_local_range_start,
            ports.reloaded_local_range_end,
        )

        wait_log_count_at_least(
            paths.frps_log_path,
            "config acknowledged",
            initial_ack_count + 1,
            timeout_seconds,
            processes,
        )
        wait_log_count_at_least(
            paths.frpc_log_path,
            "领取配置",
            initial_apply_count + 1,
            timeout_seconds,
            processes,
        )
        wait_log_count_at_least(
            paths.frps_log_path,
            "tcp tunnel listener ready",
            initial_listener_count + 2,
            timeout_seconds,
            processes,
        )
        wait_log_contains(paths.frpc_log_path, "领取配置 隧道数量2 启用2 +0 ~1 -0", timeout_seconds, processes)

        wait_for_tcp_connection_close(removed_connection, timeout_seconds)
        wait_for_tcp_connection_close(shared_connection, timeout_seconds)
        wait_for_tcp_port_close("127.0.0.1", ports.remote_range_start, timeout_seconds, processes)

        single_after_response = run_external_client(
            "127.0.0.1",
            ports.remote_single,
            single_after_payload,
            single_handle.response_prefix,
            timeout_seconds,
        )
        expected_single_after_response = single_handle.response_prefix + single_after_payload
        if single_after_response != expected_single_after_response:
            raise RuntimeError(
                "tcp range hot_reload single-port response mismatch after reload: "
                f"sent {single_after_payload!r}, received {single_after_response!r}"
            )
        wait_for_server_payload(single_handle, single_after_payload, timeout_seconds)

        shared_after_response = run_external_client(
            "127.0.0.1",
            ports.reloaded_remote_range_start,
            shared_after_payload,
            reload_range0_handle.response_prefix,
            timeout_seconds,
        )
        expected_shared_after_response = reload_range0_handle.response_prefix + shared_after_payload
        if shared_after_response != expected_shared_after_response:
            raise RuntimeError(
                "tcp range hot_reload shared-port response mismatch after reload: "
                f"sent {shared_after_payload!r}, received {shared_after_response!r}"
            )
        wait_for_server_payload(reload_range0_handle, shared_after_payload, timeout_seconds)

        added_after_response = run_external_client(
            "127.0.0.1",
            ports.reloaded_remote_range_start + 1,
            added_after_payload,
            reload_range1_handle.response_prefix,
            timeout_seconds,
        )
        expected_added_after_response = reload_range1_handle.response_prefix + added_after_payload
        if added_after_response != expected_added_after_response:
            raise RuntimeError(
                "tcp range hot_reload added-port response mismatch after reload: "
                f"sent {added_after_payload!r}, received {added_after_response!r}"
            )
        wait_for_server_payload(reload_range1_handle, added_after_payload, timeout_seconds)

        assert_tcp_received_count_stable(old_range0_handle, old_range0_count, 0.5)
        assert_tcp_received_count_stable(old_range1_handle, old_range1_count, 0.5)
    finally:
        removed_connection.close()
        shared_connection.close()

    old_range0_payloads, _ = old_range0_handle.snapshot()
    old_range1_payloads, _ = old_range1_handle.snapshot()
    reload_range0_payloads, _ = reload_range0_handle.snapshot()
    reload_range1_payloads, _ = reload_range1_handle.snapshot()

    if shared_after_payload in old_range1_payloads:
        raise RuntimeError("tcp range hot_reload unexpectedly delivered shared-port traffic to the old range-1 target")
    if added_after_payload in old_range0_payloads or added_after_payload in old_range1_payloads:
        raise RuntimeError("tcp range hot_reload unexpectedly delivered added-port traffic to an old range target")

    return {
        "verified_steps": [
            "management tunnel patch triggered a second config.push/config.ack cycle",
            "existing tcp connections on removed and overlapping range ports were closed during reload",
            "removed old range port stopped accepting new tcp connections after reload",
            "overlapping range port was rebound to the new offset base instead of reusing the old mapping",
            "newly added range port forwarded to the reloaded local target",
            "unchanged single-port tunnel was rebuilt and still forwarded after the group reload",
        ],
        "range_hot_reload_removed_response_utf8": removed_response.decode("utf-8", errors="replace"),
        "range_hot_reload_shared_response_utf8": shared_response.decode("utf-8", errors="replace"),
        "range_hot_reload_single_after_response_utf8": single_after_response.decode("utf-8", errors="replace"),
        "range_hot_reload_shared_after_response_utf8": shared_after_response.decode("utf-8", errors="replace"),
        "range_hot_reload_added_after_response_utf8": added_after_response.decode("utf-8", errors="replace"),
        "old_range_server_received_counts_after_reload": [
            len(old_range0_payloads),
            len(old_range1_payloads),
        ],
        "reloaded_range_server_received_counts": [
            len(reload_range0_payloads),
            len(reload_range1_payloads),
        ],
    }


def assert_tcp_received_count_stable(
    handle: RecordedTCPServerHandle,
    expected_count: int,
    stable_window_seconds: float,
) -> None:
    deadline = time.time() + stable_window_seconds
    while time.time() < deadline:
        received_payloads, _ = handle.snapshot()
        if len(received_payloads) != expected_count:
            raise RuntimeError(
                f"old tcp target {handle.name} unexpectedly received more payloads after reload: "
                f"got {len(received_payloads)} want {expected_count}"
            )
        time.sleep(0.05)


if __name__ == "__main__":
    sys.exit(main())

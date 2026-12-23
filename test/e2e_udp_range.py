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
from dataclasses import dataclass, field
from pathlib import Path

from e2e_common import (
    ManagedProcess,
    build_token_material,
    count_log_occurrences,
    dump_process_logs,
    expect_no_connected_udp_response,
    read_log_text,
    run_connected_udp_exchange,
    run_public_udp_client,
    start_process,
    terminate_process,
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
MANAGEMENT_SECRET = "frp-udp-range-e2e-management-secret"


@dataclass
class RecordedUDPServerHandle:
    name: str
    response_prefix: bytes
    sock: socket.socket
    thread: threading.Thread
    stop_event: threading.Event
    lock: threading.Lock = field(default_factory=threading.Lock)
    received_payloads: list[bytes] = field(default_factory=list)
    received_addrs: list[tuple[str, int]] = field(default_factory=list)
    error: str | None = None

    def snapshot(self) -> tuple[list[bytes], list[tuple[str, int]], str | None]:
        with self.lock:
            return (
                list(self.received_payloads),
                list(self.received_addrs),
                self.error,
            )


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description=(
            "Run a minimal UDP range e2e test against local frps/frpc with Python public "
            "clients and Python local UDP servers."
        ),
    )
    parser.add_argument(
        "--frps-bin",
        help="Existing frps binary path. If omitted, build one into the output workspace.",
    )
    parser.add_argument(
        "--frpc-bin",
        help="Existing frpc binary path. If omitted, build one into the output workspace.",
    )
    parser.add_argument(
        "--webui-dist",
        help="Existing built webui dist directory. If omitted, reuse frps/webui/dist or build it.",
    )
    parser.add_argument(
        "--output-dir",
        help="New or empty directory used for the isolated workspace, logs, sqlite database, and result.json.",
    )
    parser.add_argument(
        "--payload-prefix",
        default="frp-udp-range-e2e",
        help="Prefix used to derive the single and range verification payloads.",
    )
    parser.add_argument(
        "--scenario",
        default="happy_path",
        choices=SUPPORTED_SCENARIOS,
        help="UDP range e2e scenario to run. Default: happy_path.",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=DEFAULT_TIMEOUT_SECONDS,
        help=f"Timeout in seconds for readiness checks and UDP round-trips. Default: {DEFAULT_TIMEOUT_SECONDS}.",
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
    local_servers: list[RecordedUDPServerHandle] = []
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
        ports = allocate_ports("udp")
        token = build_token_material()

        stage = "write fixed data/config.json"
        print(f"[stage] {stage}")
        write_config_file(paths.config_path, ports.control, ports.management, args.frps_log_level)

        stage = "start local udp servers"
        print(f"[stage] {stage}")
        for name, port in ports.backends(args.scenario == "hot_reload"):
            handle = start_recorded_udp_server(name, "127.0.0.1", port, f"{name}:".encode("ascii"))
            local_servers.append(handle)

        stage = "start frps from isolated workspace"
        print(f"[stage] {stage}")
        frps_process = start_process(
            name="frps",
            command=[str(paths.frps_bin_path)],
            cwd=paths.workspace_dir,
            log_path=paths.frps_log_path,
        )
        processes.append(frps_process)

        base_url = f"http://127.0.0.1:{ports.management}"

        stage = "wait for frps management api and sqlite schema"
        print(f"[stage] {stage}")
        wait_http_ready(f"{base_url}/readyz", args.timeout, processes)
        wait_sqlite_schema(paths.db_path, min(args.timeout, SCHEMA_TIMEOUT_SECONDS))
        wait_log_contains(paths.frps_log_path, "frpc control listener ready", args.timeout, processes)

        stage = "seed udp single and range runtime data"
        print(f"[stage] {stage}")
        seed_runtime_data(paths.db_path, token, ports, "udp")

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
            cwd=paths.output_dir,
            log_path=paths.frpc_log_path,
            env={"FRPC_LOG_LEVEL": args.frpc_log_level},
        )
        processes.append(frpc_process)

        stage = "wait for udp single and range listeners"
        print(f"[stage] {stage}")
        wait_log_contains(paths.frps_log_path, "frpc control login succeeded", args.timeout, processes)
        wait_log_contains(paths.frps_log_path, "config acknowledged", args.timeout, processes)
        wait_log_contains(paths.frpc_log_path, "登录成功", args.timeout, processes)
        wait_log_contains(paths.frpc_log_path, "领取配置", args.timeout, processes)
        wait_log_count_at_least(paths.frps_log_path, "udp tunnel listener ready", 2, args.timeout, processes)

        stage = "run udp range scenario"
        print(f"[stage] {stage}")
        verification = run_verification_round(paths, ports, local_servers, args.payload_prefix, args.timeout, processes)
        if args.scenario == "hot_reload":
            stage = "run udp range hot reload verification"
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
            "management_url": base_url,
            "control_addr": f"127.0.0.1:{ports.control}",
            "scenario": args.scenario,
            "remote_single_addr": f"127.0.0.1:{ports.remote_single}",
            "remote_range_addrs": [f"127.0.0.1:{port}" for port in ports.remote_range_ports],
            "reloaded_remote_range_addrs": [f"127.0.0.1:{port}" for port in ports.reloaded_remote_range_ports],
            "local_single_addr": f"127.0.0.1:{ports.local_single}",
            "local_range_addrs": [f"127.0.0.1:{port}" for port in ports.local_range_ports],
            "reloaded_local_range_addrs": [f"127.0.0.1:{port}" for port in ports.reloaded_local_range_ports],
            "frps_log_path": str(paths.frps_log_path),
            "frpc_log_path": str(paths.frpc_log_path),
            "db_path": str(paths.db_path),
            "verified_steps": [
                "frps direct startup from workspace/data/config.json",
                "frps/frpc real process startup",
                "sqlite seed for one udp single tunnel and one udp range tunnel",
                "python local udp servers for single and two range targets",
                "single-port udp path still reaches the single local target",
                "same udp range tunnel reaches two different local ports by remotePort offset",
            ]
            + verification.pop("verified_steps", []),
        }
        result.update(verification)
        paths.result_json_path.write_text(json.dumps(result, indent=2), encoding="utf-8")

        print(f"[ok] udp range {args.scenario} succeeded")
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
            stop_recorded_udp_server(handle)
        for process in reversed(processes):
            terminate_process(process)


def validate_args(args: argparse.Namespace) -> None:
    if args.timeout <= 0:
        raise ValueError("--timeout must be positive")


def resolve_output_dir(args: argparse.Namespace, repo_root: Path) -> Path:
    if args.output_dir:
        return Path(args.output_dir).resolve()
    timestamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S-%f")
    return (repo_root / "test" / "tmp" / f"udp-range-e2e-{timestamp}").resolve()


def start_recorded_udp_server(name: str, host: str, port: int, response_prefix: bytes) -> RecordedUDPServerHandle:
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.bind((host, port))
    sock.settimeout(0.25)

    handle = RecordedUDPServerHandle(
        name=name,
        response_prefix=response_prefix,
        sock=sock,
        thread=threading.Thread(),
        stop_event=threading.Event(),
    )

    def serve() -> None:
        while not handle.stop_event.is_set():
            try:
                payload, addr = sock.recvfrom(65535)
            except socket.timeout:
                continue
            except OSError as exc:
                if handle.stop_event.is_set():
                    return
                with handle.lock:
                    handle.error = str(exc)
                return

            with handle.lock:
                handle.received_payloads.append(payload)
                handle.received_addrs.append((addr[0], addr[1]))

            try:
                sock.sendto(handle.response_prefix + payload, addr)
            except OSError as exc:
                with handle.lock:
                    handle.error = str(exc)
                return

    handle.thread = threading.Thread(target=serve, name=f"{name}-udp-server", daemon=True)
    handle.thread.start()
    return handle


def stop_recorded_udp_server(handle: RecordedUDPServerHandle) -> None:
    handle.stop_event.set()
    try:
        handle.sock.close()
    except OSError:
        pass
    handle.thread.join(timeout=5.0)


def run_verification_round(
    paths: RuntimePaths,
    ports: Ports,
    local_servers: list[RecordedUDPServerHandle],
    payload_prefix: str,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    handles_by_name = {handle.name: handle for handle in local_servers}
    single_payload = f"{payload_prefix}-single".encode("utf-8")
    range_payloads = [
        f"{payload_prefix}-range-0".encode("utf-8"),
        f"{payload_prefix}-range-1".encode("utf-8"),
    ]

    single_handle = handles_by_name["single"]
    single_response = run_public_udp_client("127.0.0.1", ports.remote_single, single_payload, timeout_seconds)
    expected_single = single_handle.response_prefix + single_payload
    if single_response != expected_single:
        raise RuntimeError(f"single udp response mismatch: sent {single_payload!r}, received {single_response!r}")
    wait_for_server_payload(single_handle, single_payload, timeout_seconds)

    range_responses: list[str] = []
    for index, payload in enumerate(range_payloads):
        handle = handles_by_name[f"range-{index}"]
        remote_port = ports.remote_range_start + index
        response = run_public_udp_client("127.0.0.1", remote_port, payload, timeout_seconds)
        expected = handle.response_prefix + payload
        if response != expected:
            raise RuntimeError(
                f"range udp response mismatch for remote port {remote_port}: sent {payload!r}, received {response!r}"
            )
        wait_for_server_payload(handle, payload, timeout_seconds)
        range_responses.append(response.decode("utf-8", errors="replace"))

    wait_log_count_at_least(paths.frps_log_path, "udp session opened", 3, timeout_seconds, processes)

    ensure_exact_server_payloads(single_handle, [single_payload])
    ensure_exact_server_payloads(handles_by_name["range-0"], [range_payloads[0]])
    ensure_exact_server_payloads(handles_by_name["range-1"], [range_payloads[1]])

    frps_log = read_log_text(paths.frps_log_path)
    if f"remote_port={ports.remote_single}" not in frps_log:
        raise RuntimeError(f"frps log did not record udp listener startup for remote_port={ports.remote_single}")
    if f"remote_port_start={ports.remote_range_start}" not in frps_log or f"remote_port_end={ports.remote_range_end}" not in frps_log:
        raise RuntimeError(
            "frps log did not record udp range listener startup for "
            f"remote_port_start={ports.remote_range_start} remote_port_end={ports.remote_range_end}"
        )

    frpc_log = read_log_text(paths.frpc_log_path)
    expected_startup_summaries = [
        (
            "e2e-udp-single",
            f"隧道[e2e-udp-single] 已启动 udp {ports.remote_single} -> "
            f"127.0.0.1:{ports.local_single}",
        ),
        (
            "e2e-udp-range",
            f"隧道[e2e-udp-range] 已启动 udp {ports.remote_range_start}-{ports.remote_range_end} -> "
            f"127.0.0.1:{ports.local_range_start}-{ports.local_range_end}",
        ),
    ]
    for tunnel_name, summary in expected_startup_summaries:
        if summary not in frpc_log:
            raise RuntimeError(f"frpc log did not record startup summary for tunnel {tunnel_name}: {summary}")

    single_received, single_clients, single_error = single_handle.snapshot()
    range0_received, range0_clients, range0_error = handles_by_name["range-0"].snapshot()
    range1_received, range1_clients, range1_error = handles_by_name["range-1"].snapshot()
    for server_name, error_text in [
        ("single", single_error),
        ("range-0", range0_error),
        ("range-1", range1_error),
    ]:
        if error_text is not None:
            raise RuntimeError(f"local udp server {server_name} failed: {error_text}")

    return {
        "verified_steps": [],
        "single_payload_utf8": single_payload.decode("utf-8", errors="replace"),
        "single_response_utf8": single_response.decode("utf-8", errors="replace"),
        "range_payloads_utf8": [payload.decode("utf-8", errors="replace") for payload in range_payloads],
        "range_responses_utf8": range_responses,
        "single_server_received_count": len(single_received),
        "range_server_received_counts": [len(range0_received), len(range1_received)],
        "single_server_client_addrs": [f"{host}:{port}" for host, port in single_clients],
        "range_server_client_addrs": [
            [f"{host}:{port}" for host, port in range0_clients],
            [f"{host}:{port}" for host, port in range1_clients],
        ],
    }


def wait_for_server_payload(handle: RecordedUDPServerHandle, payload: bytes, timeout_seconds: float) -> None:
    deadline = time.time() + timeout_seconds
    while time.time() < deadline:
        received_payloads, _, error_text = handle.snapshot()
        if error_text is not None:
            raise RuntimeError(f"local udp server {handle.name} failed: {error_text}")
        if payload in received_payloads:
            return
        time.sleep(0.05)

    raise TimeoutError(f"local udp server {handle.name} did not observe payload in time: {payload!r}")


def ensure_exact_server_payloads(handle: RecordedUDPServerHandle, expected_payloads: list[bytes]) -> None:
    received_payloads, _, error_text = handle.snapshot()
    if error_text is not None:
        raise RuntimeError(f"local udp server {handle.name} failed: {error_text}")
    if received_payloads != expected_payloads:
        raise RuntimeError(
            f"local udp server {handle.name} observed payloads {received_payloads!r}, expected {expected_payloads!r}"
        )


def run_hot_reload_scenario(
    paths: RuntimePaths,
    ports: Ports,
    local_servers: list[RecordedUDPServerHandle],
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
    wait_log_count_at_least(paths.frps_log_path, "udp tunnel listener ready", 2, timeout_seconds, processes)

    initial_ack_count = count_log_occurrences(paths.frps_log_path, "config acknowledged")
    initial_apply_count = count_log_occurrences(paths.frpc_log_path, "领取配置")
    initial_listener_count = count_log_occurrences(paths.frps_log_path, "udp tunnel listener ready")

    removed_payload = f"{payload_prefix}-range-reload-before-removed".encode("utf-8")
    shared_payload = f"{payload_prefix}-range-reload-before-shared".encode("utf-8")
    removed_stale_payload = f"{payload_prefix}-range-reload-after-removed".encode("utf-8")
    shared_after_payload = f"{payload_prefix}-range-reload-after-shared".encode("utf-8")
    added_after_payload = f"{payload_prefix}-range-reload-after-added".encode("utf-8")
    single_after_payload = f"{payload_prefix}-single-after-reload".encode("utf-8")

    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as removed_sock, socket.socket(
        socket.AF_INET,
        socket.SOCK_DGRAM,
    ) as shared_sock:
        removed_sock.settimeout(timeout_seconds)
        shared_sock.settimeout(timeout_seconds)
        removed_sock.connect(("127.0.0.1", ports.remote_range_start))
        shared_sock.connect(("127.0.0.1", ports.remote_range_start + 1))

        removed_response = run_connected_udp_exchange(removed_sock, removed_payload)
        expected_removed_response = old_range0_handle.response_prefix + removed_payload
        if removed_response != expected_removed_response:
            raise RuntimeError(
                "udp range hot_reload removed-port response mismatch: "
                f"sent {removed_payload!r}, received {removed_response!r}"
            )
        wait_for_server_payload(old_range0_handle, removed_payload, timeout_seconds)

        shared_response = run_connected_udp_exchange(shared_sock, shared_payload)
        expected_shared_response = old_range1_handle.response_prefix + shared_payload
        if shared_response != expected_shared_response:
            raise RuntimeError(
                "udp range hot_reload shared-port response mismatch: "
                f"sent {shared_payload!r}, received {shared_response!r}"
            )
        wait_for_server_payload(old_range1_handle, shared_payload, timeout_seconds)

        old_range0_count = len(old_range0_handle.snapshot()[0])
        old_range1_count = len(old_range1_handle.snapshot()[0])

        base_url = f"http://127.0.0.1:{ports.management}"
        opener = login_management_session(base_url, MANAGEMENT_SECRET)
        tunnel_id, group_id = load_tunnel_record(paths.db_path, "e2e-udp-range")
        patch_range_tunnel_via_management(
            opener,
            base_url,
            tunnel_id,
            group_id,
            "e2e-udp-range",
            "udp",
            ports.reloaded_remote_range_start,
            ports.reloaded_remote_range_end,
            ports.reloaded_local_range_start,
            ports.reloaded_local_range_end,
        )
        assert_tunnel_mapping(
            paths.db_path,
            "e2e-udp-range",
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
            "udp tunnel listener ready",
            initial_listener_count + 2,
            timeout_seconds,
            processes,
        )
        wait_log_contains(paths.frpc_log_path, "领取配置 隧道数量2 启用2 +0 ~1 -0", timeout_seconds, processes)

        expect_no_connected_udp_response(removed_sock, removed_stale_payload, min(timeout_seconds, 2.0))
        assert_udp_received_count_stable(old_range0_handle, old_range0_count, 0.5)

        shared_after_response = run_connected_udp_exchange(shared_sock, shared_after_payload)
        expected_shared_after_response = reload_range0_handle.response_prefix + shared_after_payload
        if shared_after_response != expected_shared_after_response:
            raise RuntimeError(
                "udp range hot_reload shared-port response mismatch after reload: "
                f"sent {shared_after_payload!r}, received {shared_after_response!r}"
            )
        wait_for_server_payload(reload_range0_handle, shared_after_payload, timeout_seconds)
        assert_udp_received_count_stable(old_range1_handle, old_range1_count, 0.5)

    added_after_response = run_public_udp_client(
        "127.0.0.1",
        ports.reloaded_remote_range_start + 1,
        added_after_payload,
        timeout_seconds,
    )
    expected_added_after_response = reload_range1_handle.response_prefix + added_after_payload
    if added_after_response != expected_added_after_response:
        raise RuntimeError(
            "udp range hot_reload added-port response mismatch after reload: "
            f"sent {added_after_payload!r}, received {added_after_response!r}"
        )
    wait_for_server_payload(reload_range1_handle, added_after_payload, timeout_seconds)

    single_after_response = run_public_udp_client("127.0.0.1", ports.remote_single, single_after_payload, timeout_seconds)
    expected_single_after_response = single_handle.response_prefix + single_after_payload
    if single_after_response != expected_single_after_response:
        raise RuntimeError(
            "udp range hot_reload single-port response mismatch after reload: "
            f"sent {single_after_payload!r}, received {single_after_response!r}"
        )
    wait_for_server_payload(single_handle, single_after_payload, timeout_seconds)

    old_range0_payloads, _, old_range0_error = old_range0_handle.snapshot()
    old_range1_payloads, _, old_range1_error = old_range1_handle.snapshot()
    reload_range0_payloads, _, reload_range0_error = reload_range0_handle.snapshot()
    reload_range1_payloads, _, reload_range1_error = reload_range1_handle.snapshot()
    for server_name, error_text in [
        ("range-0", old_range0_error),
        ("range-1", old_range1_error),
        ("reload-range-0", reload_range0_error),
        ("reload-range-1", reload_range1_error),
    ]:
        if error_text is not None:
            raise RuntimeError(f"local udp server {server_name} failed during hot_reload: {error_text}")

    if shared_after_payload in old_range1_payloads:
        raise RuntimeError("udp range hot_reload unexpectedly delivered shared-port traffic to the old range-1 target")
    if added_after_payload in old_range0_payloads or added_after_payload in old_range1_payloads:
        raise RuntimeError("udp range hot_reload unexpectedly delivered added-port traffic to an old range target")

    return {
        "verified_steps": [
            "management tunnel patch triggered a second config.push/config.ack cycle",
            "frpc closed prior udp sessions for the range tunnel during reload",
            "removed old range port stopped replying after reload",
            "overlapping range port reopened with the new offset base on the same public socket",
            "newly added range port forwarded to the reloaded local target",
            "unchanged single-port udp tunnel was rebuilt and still forwarded after the group reload",
        ],
        "range_hot_reload_removed_response_utf8": removed_response.decode("utf-8", errors="replace"),
        "range_hot_reload_shared_response_utf8": shared_response.decode("utf-8", errors="replace"),
        "range_hot_reload_shared_after_response_utf8": shared_after_response.decode("utf-8", errors="replace"),
        "range_hot_reload_added_after_response_utf8": added_after_response.decode("utf-8", errors="replace"),
        "range_hot_reload_single_after_response_utf8": single_after_response.decode("utf-8", errors="replace"),
        "old_range_server_received_counts_after_reload": [
            len(old_range0_payloads),
            len(old_range1_payloads),
        ],
        "reloaded_range_server_received_counts": [
            len(reload_range0_payloads),
            len(reload_range1_payloads),
        ],
    }


def assert_udp_received_count_stable(
    handle: RecordedUDPServerHandle,
    expected_count: int,
    stable_window_seconds: float,
) -> None:
    deadline = time.time() + stable_window_seconds
    while time.time() < deadline:
        received_payloads, _, error_text = handle.snapshot()
        if error_text is not None:
            raise RuntimeError(f"local udp server {handle.name} failed: {error_text}")
        if len(received_payloads) != expected_count:
            raise RuntimeError(
                f"old udp target {handle.name} unexpectedly received more payloads after reload: "
                f"got {len(received_payloads)} want {expected_count}"
            )
        time.sleep(0.05)


if __name__ == "__main__":
    sys.exit(main())

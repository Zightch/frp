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
    RATE_POLICY_TABLES,
    build_token_material,
    count_log_occurrences,
    dump_process_logs,
    expect_no_connected_udp_response,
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
    assert_single_tunnel_mapping,
    load_tunnel_record,
    login_management_session,
    logout_management_session,
    patch_single_tunnel_via_management,
    request_json,
)
from e2e_rate_limit import run_rate_limit_scenario
from e2e_single import (
    Ports,
    allocate_ports,
    seed_runtime_data,
)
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
IDLE_CLEANUP_WAIT_SECONDS = 45.0
SUPPORTED_SCENARIOS = (
    "happy_path",
    "idle_cleanup",
    "session_limit",
    "hot_reload",
    "rate_limit_independent",
    "rate_limit_shared",
    "rate_limit_reload",
)
MANAGEMENT_SECRET = "frp-udp-e2e-management-secret"


@dataclass
class UDPEchoServerHandle:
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
            "Run a minimal UDP single-port e2e test against local frps/frpc with a "
            "Python public client and a Python local UDP server."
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
        "--payload",
        default="frp-udp-e2e-payload",
        help="UDP datagram payload sent by the public client and expected back from the local UDP server.",
    )
    parser.add_argument(
        "--scenario",
        default="happy_path",
        choices=SUPPORTED_SCENARIOS,
        help="UDP e2e scenario to run. Default: happy_path.",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=DEFAULT_TIMEOUT_SECONDS,
        help=f"Timeout in seconds for startup checks and the UDP round-trip. Default: {DEFAULT_TIMEOUT_SECONDS}.",
    )
    parser.add_argument(
        "--frps-log-level",
        default="info",
        choices=("debug", "info", "warn", "error"),
        help="frps log level written into the generated config file.",
    )
    parser.add_argument(
        "--frpc-log-level",
        default=None,
        choices=("debug", "info", "warn", "error"),
        help="FRPC_LOG_LEVEL for frpc. idle_cleanup and session_limit require debug logs.",
    )
    args = parser.parse_args()
    if args.scenario in ("idle_cleanup", "session_limit"):
        if args.frpc_log_level not in (None, "debug"):
            parser.error(f"{args.scenario} requires --frpc-log-level debug to verify udp.close")
        args.frpc_log_level = "debug"
    elif args.frpc_log_level is None:
        args.frpc_log_level = "info"
    return args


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
    echo_servers: list[UDPEchoServerHandle] = []
    initial_echo_server: UDPEchoServerHandle | None = None
    ports: Ports | None = None

    try:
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
        wait_sqlite_schema(paths.db_path, min(args.timeout, SCHEMA_TIMEOUT_SECONDS), RATE_POLICY_TABLES)
        wait_log_contains(paths.frps_log_path, "frpc control listener ready", args.timeout, processes)

        stage = "seed udp runtime data"
        print(f"[stage] {stage}")
        seed_runtime_data(paths.db_path, token, ports, args.scenario, "udp")

        stage = "start python local udp echo server"
        print(f"[stage] {stage}")
        initial_echo_server = start_udp_echo_server("127.0.0.1", ports.echo)
        echo_servers.append(initial_echo_server)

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

        stage = "wait for udp tunnel readiness"
        print(f"[stage] {stage}")
        wait_log_contains(paths.frps_log_path, "frpc control login succeeded", args.timeout, processes)
        wait_log_contains(paths.frps_log_path, "config acknowledged", args.timeout, processes)
        wait_log_contains(paths.frps_log_path, "udp tunnel listener ready", args.timeout, processes)
        wait_log_contains(paths.frpc_log_path, "登录成功", args.timeout, processes)
        wait_log_contains(paths.frpc_log_path, "领取配置", args.timeout, processes)

        stage = f"run udp scenario {args.scenario}"
        print(f"[stage] {stage}")
        payload = args.payload.encode("utf-8")
        if initial_echo_server is None:
            raise RuntimeError("initial udp echo server was not started")

        if args.scenario == "happy_path":
            scenario_summary = run_happy_path_scenario(paths, ports, initial_echo_server, payload, args.timeout, processes)
        elif args.scenario == "session_limit":
            scenario_summary = run_session_limit_scenario(paths, ports, args.timeout, processes)
        elif args.scenario == "idle_cleanup":
            scenario_summary = run_idle_cleanup_scenario(paths, ports, initial_echo_server, payload, args.timeout, processes)
        elif args.scenario == "hot_reload":
            stage = "start reload udp echo server"
            print(f"[stage] {stage}")
            reload_echo_server = start_udp_echo_server("127.0.0.1", ports.reloaded_echo)
            echo_servers.append(reload_echo_server)

            stage = f"run udp scenario {args.scenario}"
            print(f"[stage] {stage}")
            scenario_summary = run_hot_reload_scenario(
                paths,
                ports,
                initial_echo_server,
                reload_echo_server,
                payload,
                args.timeout,
                processes,
            )
        elif args.scenario.startswith("rate_limit_"):
            if args.scenario != "rate_limit_reload":
                stage = "start second udp echo server"
                print(f"[stage] {stage}")
                echo_servers.append(start_udp_echo_server("127.0.0.1", ports.reloaded_echo))
            stage = f"run udp scenario {args.scenario}"
            print(f"[stage] {stage}")
            scenario_summary = run_rate_limit_scenario(
                "udp", args.scenario, paths, ports, MANAGEMENT_SECRET, payload, args.timeout, processes,
            )
        else:
            raise RuntimeError(f"unsupported scenario: {args.scenario}")

        received_payloads, received_addrs, server_error = initial_echo_server.snapshot()
        if server_error is not None:
            raise RuntimeError(f"local udp server failed: {server_error}")

        summary = {
            "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
            "output_dir": str(paths.output_dir),
            "workspace_dir": str(paths.workspace_dir),
            "management_url": base_url,
            "control_addr": f"127.0.0.1:{ports.control}",
            "remote_udp_addr": f"127.0.0.1:{ports.remote}",
            "local_udp_addr": f"127.0.0.1:{ports.echo}",
            "scenario": args.scenario,
            "payload_utf8": args.payload,
            "frps_log_path": str(paths.frps_log_path),
            "frpc_log_path": str(paths.frpc_log_path),
            "db_path": str(paths.db_path),
            "local_server_received_count": len(received_payloads),
            "local_server_last_addr": None if not received_addrs else f"{received_addrs[-1][0]}:{received_addrs[-1][1]}",
            "verified_steps": [
                "frps direct startup from workspace/data/config.json",
                "sqlite seed for a single enabled udp tunnel",
                "python local udp echo server startup",
                "frpc login and config apply",
                "frps udp tunnel listener startup",
            ]
            + scenario_summary.pop("verified_steps"),
        }
        summary.update(scenario_summary)
        paths.result_json_path.write_text(json.dumps(summary, indent=2), encoding="utf-8")

        print(f"[ok] udp single-port {args.scenario} succeeded")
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
        for echo_server in reversed(echo_servers):
            stop_udp_echo_server(echo_server)
        for process in reversed(processes):
            terminate_process(process)


def validate_args(args: argparse.Namespace) -> None:
    if args.timeout <= 0:
        raise ValueError("--timeout must be positive")


def resolve_output_dir(args: argparse.Namespace, repo_root: Path) -> Path:
    if args.output_dir:
        return Path(args.output_dir).resolve()
    timestamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S-%f")
    return (repo_root / "test" / "tmp" / f"udp-e2e-{timestamp}").resolve()


def start_udp_echo_server(host: str, port: int) -> UDPEchoServerHandle:
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    sock.bind((host, port))
    sock.settimeout(0.25)

    handle = UDPEchoServerHandle(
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
                sock.sendto(payload, addr)
            except OSError as exc:
                with handle.lock:
                    handle.error = str(exc)
                return

    handle.thread = threading.Thread(target=serve, name="udp-echo-server", daemon=True)
    handle.thread.start()
    return handle


def stop_udp_echo_server(handle: UDPEchoServerHandle) -> None:
    handle.stop_event.set()
    try:
        handle.sock.close()
    except OSError:
        pass
    handle.thread.join(timeout=5.0)


def wait_for_udp_payload(handle: UDPEchoServerHandle, payload: bytes, timeout_seconds: float) -> None:
    deadline = time.time() + timeout_seconds
    while time.time() < deadline:
        received_payloads, _, error_text = handle.snapshot()
        if error_text is not None:
            raise RuntimeError(f"local udp server failed: {error_text}")
        if payload in received_payloads:
            return
        time.sleep(0.05)

    raise TimeoutError(f"local udp server did not observe payload in time: {payload!r}")


def run_happy_path_scenario(
    paths: RuntimePaths,
    ports: Ports,
    echo_server: UDPEchoServerHandle,
    payload: bytes,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    response = run_public_udp_client("127.0.0.1", ports.remote, payload, timeout_seconds)
    if response != payload:
        raise RuntimeError(f"udp echo mismatch: sent {payload!r}, received {response!r}")

    wait_for_udp_payload(echo_server, payload, min(timeout_seconds, 10.0))
    wait_log_count_at_least(paths.frps_log_path, "udp session opened", 1, timeout_seconds, processes)

    return {
        "verified_steps": [
            "python public udp client single-datagram round-trip",
        ],
        "response_utf8": response.decode("utf-8", errors="replace"),
    }


def run_session_limit_scenario(
    paths: RuntimePaths,
    ports: Ports,
    timeout: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    base = f"http://127.0.0.1:{ports.management}"
    opener = login_management_session(base, MANAGEMENT_SECRET)
    try:
        api = f"{base}/api/v1"
        tunnel = request_json(opener, "GET", f"{api}/tunnels")["items"][0]
        tunnel["max_udp_sessions"] = 2
        request_json(opener, "PATCH", f"{api}/tunnels/{tunnel['id']}", tunnel)
        wait_log_count_at_least(paths.frps_log_path, "udp tunnel listener ready", 2, timeout, processes)
        with (
            socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as first,
            socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as second,
            socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as third,
        ):
            for sock in (first, second, third):
                sock.settimeout(timeout)
                sock.connect(("127.0.0.1", ports.remote))

            def exchange(sock: socket.socket, data: bytes) -> None:
                if run_connected_udp_exchange(sock, data) != data:
                    raise RuntimeError(f"UDP payload mismatch ({len(data)} bytes)")

            exchange(first, b"first")
            exchange(second, b"second")
            # 65535 minus the IPv4 and UDP headers.
            exchange(first, (bytes(range(256)) * 256)[:65507])
            exchange(third, b"third")
            exchange(first, b"still active")
            close_reason = "reason=5 message=udp session capacity reached"
            wait_log_count_at_least(paths.frpc_log_path, close_reason, 1, timeout, processes)
            if count_log_occurrences(paths.frps_log_path, "udp session opened") != 3:
                raise RuntimeError("most recently used peer was evicted")
            request_json(opener, "PUT", f"{api}/settings/udp-sessions", {"max_udp_sessions": 1})
            wait_log_count_at_least(paths.frpc_log_path, close_reason, 2, timeout, processes)
            exchange(first, b"survived global shrink")
            exchange(second, b"reopened")
            wait_log_count_at_least(paths.frpc_log_path, close_reason, 3, timeout, processes)
            if count_log_occurrences(paths.frps_log_path, "udp session opened") != 4:
                raise RuntimeError("unexpected session count after global limit change")
    finally:
        logout_management_session(opener, base)
    return {"verified_steps": [
        "UDP tunnel limit reload, peer reuse and LRU eviction",
        "65507-byte IPv4 UDP echo",
        "global limit decrease on sweep and frpc close notifications",
    ]}


def run_idle_cleanup_scenario(
    paths: RuntimePaths,
    ports: Ports,
    echo_server: UDPEchoServerHandle,
    payload: bytes,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    first_payload = payload + b"-first"
    second_payload = payload + b"-second"
    idle_wait_timeout = max(timeout_seconds, IDLE_CLEANUP_WAIT_SECONDS)

    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.settimeout(timeout_seconds)
        sock.connect(("127.0.0.1", ports.remote))

        first_response = run_connected_udp_exchange(sock, first_payload)
        if first_response != first_payload:
            raise RuntimeError(f"first udp echo mismatch: sent {first_payload!r}, received {first_response!r}")

        wait_for_udp_payload(echo_server, first_payload, min(timeout_seconds, 10.0))
        wait_log_count_at_least(paths.frps_log_path, "udp session opened", 1, timeout_seconds, processes)

        wait_log_count_at_least(
            paths.frps_log_path,
            "udp session closed for idle timeout",
            1,
            idle_wait_timeout,
            processes,
        )
        wait_log_contains(paths.frpc_log_path, "reason=8 message=udp session idle timeout", timeout_seconds, processes)

        second_response = run_connected_udp_exchange(sock, second_payload)
        if second_response != second_payload:
            raise RuntimeError(f"second udp echo mismatch: sent {second_payload!r}, received {second_response!r}")

        wait_for_udp_payload(echo_server, second_payload, min(timeout_seconds, 10.0))
        wait_log_count_at_least(paths.frps_log_path, "udp session opened", 2, timeout_seconds, processes)

    received_payloads, received_addrs, server_error = echo_server.snapshot()
    if server_error is not None:
        raise RuntimeError(f"local udp server failed: {server_error}")

    unique_addrs = unique_udp_addrs(received_addrs)

    return {
        "verified_steps": [
            "python public udp client round-trip before idle timeout",
            "frps idle cleanup after about 30 seconds of inactivity",
            "frpc udp.close receipt and local udp session release signal in logs",
            "same public udp client round-trip after idle cleanup-triggered reopen",
        ],
        "idle_cleanup_observed": True,
        "first_response_utf8": first_response.decode("utf-8", errors="replace"),
        "second_response_utf8": second_response.decode("utf-8", errors="replace"),
        "local_server_unique_source_addrs": [f"{host}:{port}" for host, port in unique_addrs],
        "local_server_unique_source_addr_count": len(unique_addrs),
        "local_server_received_payload_count": len(received_payloads),
    }


def run_hot_reload_scenario(
    paths: RuntimePaths,
    ports: Ports,
    echo_server: UDPEchoServerHandle,
    reload_echo_server: UDPEchoServerHandle,
    payload: bytes,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    wait_log_count_at_least(paths.frps_log_path, "config acknowledged", 1, timeout_seconds, processes)
    wait_log_count_at_least(paths.frpc_log_path, "领取配置", 1, timeout_seconds, processes)
    wait_log_count_at_least(paths.frps_log_path, "udp tunnel listener ready", 1, timeout_seconds, processes)

    initial_ack_count = count_log_occurrences(paths.frps_log_path, "config acknowledged")
    initial_apply_count = count_log_occurrences(paths.frpc_log_path, "领取配置")
    initial_listener_count = count_log_occurrences(paths.frps_log_path, "udp tunnel listener ready")

    first_payload = payload + b"-before"
    stale_payload = payload + b"-stale"
    second_payload = payload + b"-after"

    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as old_sock:
        old_sock.settimeout(timeout_seconds)
        old_sock.connect(("127.0.0.1", ports.remote))

        first_response = run_connected_udp_exchange(old_sock, first_payload)
        if first_response != first_payload:
            raise RuntimeError(f"hot_reload first udp echo mismatch: sent {first_payload!r}, received {first_response!r}")

        wait_for_udp_payload(echo_server, first_payload, min(timeout_seconds, 10.0))
        received_before_stale = len(echo_server.snapshot()[0])

        base_url = f"http://127.0.0.1:{ports.management}"
        opener = login_management_session(base_url, MANAGEMENT_SECRET)
        try:
            tunnel_id, group_id = load_tunnel_record(paths.db_path, "e2e-udp")
            patch_single_tunnel_via_management(
                opener,
                base_url,
                tunnel_id,
                group_id,
                "e2e-udp",
                "udp",
                ports.reloaded_remote,
                ports.reloaded_echo,
            )
            assert_single_tunnel_mapping(
                paths.db_path,
                "e2e-udp",
                ports.reloaded_remote,
                ports.reloaded_echo,
            )
        finally:
            logout_management_session(opener, base_url)

        wait_log_count_at_least(paths.frps_log_path, "config acknowledged", initial_ack_count + 1, timeout_seconds, processes)
        wait_log_count_at_least(paths.frpc_log_path, "领取配置", initial_apply_count + 1, timeout_seconds, processes)
        wait_log_count_at_least(
            paths.frps_log_path,
            "udp tunnel listener ready",
            initial_listener_count + 1,
            timeout_seconds,
            processes,
        )
        wait_log_contains(paths.frpc_log_path, "+0 ~1 -0", timeout_seconds, processes)

        expect_no_connected_udp_response(old_sock, stale_payload, min(timeout_seconds, 2.0))
        assert_udp_received_count_stable(echo_server, received_before_stale, 0.5)

    second_response = run_public_udp_client("127.0.0.1", ports.reloaded_remote, second_payload, timeout_seconds)
    if second_response != second_payload:
        raise RuntimeError(f"hot_reload second udp echo mismatch: sent {second_payload!r}, received {second_response!r}")

    wait_for_udp_payload(reload_echo_server, second_payload, min(timeout_seconds, 10.0))

    old_received_payloads, _, old_server_error = echo_server.snapshot()
    if old_server_error is not None:
        raise RuntimeError(f"old local udp server failed during hot_reload: {old_server_error}")
    if second_payload in old_received_payloads:
        raise RuntimeError("hot_reload unexpectedly delivered the second payload to the old udp target")

    reload_received_payloads, _, reload_server_error = reload_echo_server.snapshot()
    if reload_server_error is not None:
        raise RuntimeError(f"reloaded local udp server failed during hot_reload: {reload_server_error}")

    return {
        "verified_steps": [
            "python public udp client round-trip before reload",
            "management tunnel patch triggered a second config.push/config.ack cycle",
            "frpc closed the previous udp session during reload",
            "old udp public endpoint stopped forwarding after reload",
            "new udp public endpoint forwarded to the reloaded local target",
        ],
        "first_response_utf8": first_response.decode("utf-8", errors="replace"),
        "second_response_utf8": second_response.decode("utf-8", errors="replace"),
        "old_local_server_received_payload_count": len(old_received_payloads),
        "reloaded_local_server_received_payload_count": len(reload_received_payloads),
    }


def assert_udp_received_count_stable(
    handle: UDPEchoServerHandle,
    expected_count: int,
    stable_window_seconds: float,
) -> None:
    deadline = time.time() + stable_window_seconds
    while time.time() < deadline:
        received_payloads, _, error_text = handle.snapshot()
        if error_text is not None:
            raise RuntimeError(f"local udp server failed: {error_text}")
        if len(received_payloads) != expected_count:
            raise RuntimeError(
                f"old udp target unexpectedly received more payloads after reload: got {len(received_payloads)} want {expected_count}",
            )
        time.sleep(0.05)


def unique_udp_addrs(addrs: list[tuple[str, int]]) -> list[tuple[str, int]]:
    unique: list[tuple[str, int]] = []
    seen: set[tuple[str, int]] = set()
    for addr in addrs:
        if addr in seen:
            continue
        seen.add(addr)
        unique.append(addr)
    return unique


def format_ports(ports: Ports) -> str:
    return (
        f"control_port={ports.control} "
        f"management_port={ports.management} "
        f"remote_udp_port={ports.remote} "
        f"local_udp_port={ports.echo} "
        f"reloaded_remote_udp_port={ports.reloaded_remote} "
        f"reloaded_local_udp_port={ports.reloaded_echo}"
    )


if __name__ == "__main__":
    sys.exit(main())

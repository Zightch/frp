#!/usr/bin/env python3
from __future__ import annotations

import argparse
import shutil
import socket
import sqlite3
import sys
import tempfile
import time
from contextlib import closing
from dataclasses import dataclass
from pathlib import Path

from e2e_common import (
    ManagedProcess,
    RATE_POLICY_TABLES,
    TokenMaterial,
    build_token_material,
    count_log_occurrences,
    dump_process_logs,
    ensure_processes_alive,
    init_sqlite_db,
    read_log_text,
    start_process,
    tcp_connectable,
    terminate_process,
    wait_for_tcp_connection_close,
    wait_for_tcp_port_close,
    wait_http_ready,
    wait_log_contains,
    wait_log_count_at_least,
    wait_sqlite_schema,
)
from e2e_diagnostics import validate_diagnostics_scenario
from e2e_management import (
    assert_single_tunnel_mapping,
    load_tunnel_record,
    login_management_session,
    logout_management_session,
    patch_single_tunnel_via_management,
)
from e2e_rate_limit import run_rate_limit_scenario
from e2e_single import (
    Ports,
    allocate_ports,
    seed_runtime_data,
)
from e2e_tcp_echo import (
    EchoServerHandle,
    ExternalClientAttempt,
    run_echo_server,
    run_external_client,
    run_external_client_exchange,
    run_external_client_expect_failure,
    wait_for_echo_payload,
)
from e2e_workspace import (
    RuntimePaths,
    build_or_resolve_binaries,
    build_runtime_paths,
    prepare_output_dirs,
    resolve_webui_dist,
    write_config_file,
)


DEFAULT_TIMEOUT_SECONDS = 30.0
SCHEMA_TIMEOUT_SECONDS = 15.0
SUPPORTED_SCENARIOS = (
    "happy_path",
    "bad_token",
    "disabled_group",
    "disabled_tunnel",
    "local_unavailable",
    "hot_reload",
    "rate_limit_independent",
    "rate_limit_shared",
    "rate_limit_reload",
)
BAD_TOKEN_ERROR_CODE = 1110
BAD_TOKEN_ERROR_TEXT = "login failed"
DISABLED_GROUP_ERROR_CODE = 1103
DISABLED_GROUP_ERROR_TEXT = "proxy group is disabled"
NEGATIVE_STABILITY_WINDOW_SECONDS = 2.0
MANAGEMENT_SECRET = "frp-tcp-e2e-management-secret"


@dataclass
class RunObservations:
    external_attempt: ExternalClientAttempt | None = None


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Run a minimal TCP single-port e2e test against local frps/frpc.",
    )
    parser.add_argument(
        "--frps-bin",
        help="Existing frps binary path. If omitted, the script builds one into a temp directory.",
    )
    parser.add_argument(
        "--frpc-bin",
        help="Existing frpc binary path. If omitted, the script builds one into a temp directory.",
    )
    parser.add_argument(
        "--webui-dist",
        help="Existing built webui dist directory. If omitted, reuse frps/webui/dist or build it.",
    )
    parser.add_argument(
        "--payload",
        default="frp-e2e-payload",
        help="Payload sent by the external client and expected back from the echo server.",
    )
    parser.add_argument(
        "--scenario",
        default="happy_path",
        choices=SUPPORTED_SCENARIOS,
        help="Test scenario to run. Default: happy_path.",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=DEFAULT_TIMEOUT_SECONDS,
        help=f"Timeout in seconds for readiness checks and the TCP round-trip. Default: {DEFAULT_TIMEOUT_SECONDS}.",
    )
    parser.add_argument(
        "--keep-temp",
        action="store_true",
        help="Keep the temporary working directory for inspection after the run.",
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

    timeout = max(args.timeout, 1.0)
    stage = "prepare workspace"
    processes: list[ManagedProcess] = []
    echo_handles: list[EchoServerHandle] = []
    initial_echo_handle: EchoServerHandle | None = None
    ports: Ports | None = None
    observations = RunObservations()

    temp_root = Path(tempfile.mkdtemp(prefix="frp-e2e-"))
    paths = build_runtime_paths(temp_root)

    try:
        print(f"[info] scenario={args.scenario}")
        print(f"[stage] {stage}")
        prepare_output_dirs(paths.output_dir)

        stage = "build or resolve binaries"
        print(f"[stage] {stage}")
        binaries = build_or_resolve_binaries(args, repo_root, temp_root)

        stage = "build or resolve webui dist"
        print(f"[stage] {stage}")
        shutil.copytree(resolve_webui_dist(args, repo_root), paths.webui_dist_dir)

        stage = "allocate ports and token"
        print(f"[stage] {stage}")
        ports = allocate_ports("tcp")
        token = build_token_material()

        stage = "create sqlite file and frps config"
        print(f"[stage] {stage}")
        init_sqlite_db(paths.db_path)
        write_config_file(paths.config_path, ports.control, ports.management, args.frps_log_level)

        stage = "start frps"
        print(f"[stage] {stage}")
        frps_process = start_process(
            name="frps",
            command=[str(binaries["frps"])],
            cwd=paths.workspace_dir,
            log_path=paths.frps_log_path,
        )
        processes.append(frps_process)

        stage = "wait for frps management api"
        print(f"[stage] {stage}")
        wait_http_ready(
            url=f"http://127.0.0.1:{ports.management}/readyz",
            timeout_seconds=timeout,
            processes=processes,
        )

        stage = "wait for frps control listener and schema bootstrap"
        print(f"[stage] {stage}")
        wait_log_contains(paths.frps_log_path, "frpc control listener ready", timeout, processes)
        wait_sqlite_schema(paths.db_path, SCHEMA_TIMEOUT_SECONDS, RATE_POLICY_TABLES)

        stage = "seed runtime data"
        print(f"[stage] {stage}")
        seed_runtime_data(paths.db_path, token, ports, args.scenario, "tcp")

        if args.scenario in (
            "happy_path",
            "hot_reload",
            "rate_limit_independent",
            "rate_limit_shared",
            "rate_limit_reload",
        ):
            stage = "start echo server"
            print(f"[stage] {stage}")
            initial_echo_handle = run_echo_server("127.0.0.1", ports.echo)
            echo_handles.append(initial_echo_handle)

        stage = "start frpc"
        print(f"[stage] {stage}")
        frpc_process = start_process(
            name=f"frpc[{args.scenario}]",
            command=[
                str(binaries["frpc"]),
                "--server",
                f"127.0.0.1:{ports.control}",
                "--key",
                token_value_for_scenario(args.scenario, token),
            ],
            cwd=repo_root / "frpc",
            log_path=paths.frpc_log_path,
            env={"FRPC_LOG_LEVEL": args.frpc_log_level},
        )
        processes.append(frpc_process)

        if args.scenario in (
            "happy_path",
            "hot_reload",
            "rate_limit_independent",
            "rate_limit_shared",
            "rate_limit_reload",
        ):
            stage = "wait for remote tcp listener"
            print(f"[stage] {stage}")
            wait_log_contains(paths.frps_log_path, "tcp tunnel listener ready", timeout, processes)

        if args.scenario == "happy_path":
            stage = "run external client echo round-trip"
            print(f"[stage] {stage}")
            payload = args.payload.encode("utf-8")
            response = run_external_client("127.0.0.1", ports.remote, payload, timeout)
            if response != payload:
                raise RuntimeError(
                    f"echo mismatch: sent {payload!r}, received {response!r}",
                )

            stage = "validate diagnostics counters and capture"
            print(f"[stage] {stage}")
            validate_diagnostics_scenario(ports, MANAGEMENT_SECRET, timeout)

            print("[ok] tcp single-port happy_path succeeded")
        elif args.scenario == "bad_token":
            stage = "validate bad token rejection"
            print(f"[stage] {stage}")
            validate_bad_token_scenario(paths, ports, timeout, processes, args.frpc_log_level)
            print("[ok] tcp single-port bad_token rejected invalid token as expected")
        elif args.scenario == "disabled_group":
            stage = "validate disabled group rejection"
            print(f"[stage] {stage}")
            validate_disabled_group_scenario(paths, ports, timeout, processes, args.frpc_log_level)
            print("[ok] tcp single-port disabled_group rejected disabled proxy group as expected")
        elif args.scenario == "disabled_tunnel":
            stage = "validate disabled tunnel has no remote listener"
            print(f"[stage] {stage}")
            validate_disabled_tunnel_scenario(paths, ports, timeout, processes)
            print("[ok] tcp single-port disabled_tunnel kept remote listener closed as expected")
        elif args.scenario == "local_unavailable":
            stage = "validate local target dial failure"
            print(f"[stage] {stage}")
            validate_local_unavailable_scenario(
                paths,
                ports,
                args.payload.encode("utf-8"),
                timeout,
                processes,
                observations,
            )
            print("[ok] tcp single-port local_unavailable rejected missing local target as expected")
        elif args.scenario == "hot_reload":
            if initial_echo_handle is None:
                raise RuntimeError("hot_reload requires the initial tcp echo server")

            stage = "start reload echo server"
            print(f"[stage] {stage}")
            reload_echo_handle = run_echo_server("127.0.0.1", ports.reloaded_echo)
            echo_handles.append(reload_echo_handle)

            stage = "validate online hot reload"
            print(f"[stage] {stage}")
            validate_hot_reload_scenario(
                paths,
                ports,
                initial_echo_handle,
                reload_echo_handle,
                args.payload.encode("utf-8"),
                timeout,
                processes,
            )
            print("[ok] tcp single-port hot_reload replaced old runtime and applied new target")
        elif args.scenario.startswith("rate_limit_"):
            if args.scenario != "rate_limit_reload":
                stage = "start second tcp echo server"
                print(f"[stage] {stage}")
                echo_handles.append(run_echo_server("127.0.0.1", ports.reloaded_echo))
            stage = f"validate tcp {args.scenario}"
            print(f"[stage] {stage}")
            run_rate_limit_scenario(
                "tcp", args.scenario, paths, ports, MANAGEMENT_SECRET, args.payload.encode("utf-8"), timeout, processes,
            )
            print(f"[ok] tcp single-port {args.scenario} succeeded")
        else:
            raise RuntimeError(f"unsupported scenario: {args.scenario}")

        print(f"[info] temp_root={paths.output_dir}")
        print(f"[info] db_path={paths.db_path}")
        print(f"[info] {format_ports(ports)}")
        return 0
    except Exception as exc:
        print(f"[FAIL] stage={stage}: {exc}", file=sys.stderr)
        print(f"[FAIL] scenario={args.scenario}", file=sys.stderr)
        print(f"[FAIL] expected={scenario_expectation_summary(args.scenario)}", file=sys.stderr)
        print(
            f"[FAIL] actual={scenario_actual_summary(args.scenario, paths, processes, observations)}",
            file=sys.stderr,
        )
        print(f"[FAIL] temp_root={paths.output_dir}", file=sys.stderr)
        print(f"[FAIL] db_path={paths.db_path}", file=sys.stderr)
        if ports is not None:
            print(f"[FAIL] {format_ports(ports)}", file=sys.stderr)
        dump_process_logs(processes)
        return 1
    finally:
        cleanup(processes, echo_handles, paths.output_dir, args.keep_temp)


def token_value_for_scenario(scenario: str, token: TokenMaterial) -> str:
    if scenario == "bad_token":
        return token.token_id + mutate_hex_secret(token.token_secret)
    if scenario in SUPPORTED_SCENARIOS:
        return token.frpc_token
    raise ValueError(f"unsupported scenario: {scenario}")


def mutate_hex_secret(secret: str) -> str:
    if not secret:
        raise ValueError("token secret is empty")

    first = "0" if secret[0] != "0" else "1"
    return first + secret[1:]


def validate_bad_token_scenario(
    paths: RuntimePaths,
    ports: Ports,
    timeout_seconds: float,
    processes: list[ManagedProcess],
    frpc_log_level: str,
) -> None:
    validate_auth_rejection_scenario(
        scenario="bad_token",
        paths=paths,
        ports=ports,
        timeout_seconds=timeout_seconds,
        processes=processes,
        frpc_log_level=frpc_log_level,
        error_code=BAD_TOKEN_ERROR_CODE,
        error_text=BAD_TOKEN_ERROR_TEXT,
    )


def validate_disabled_group_scenario(
    paths: RuntimePaths,
    ports: Ports,
    timeout_seconds: float,
    processes: list[ManagedProcess],
    frpc_log_level: str,
) -> None:
    validate_auth_rejection_scenario(
        scenario="disabled_group",
        paths=paths,
        ports=ports,
        timeout_seconds=timeout_seconds,
        processes=processes,
        frpc_log_level=frpc_log_level,
        error_code=DISABLED_GROUP_ERROR_CODE,
        error_text=DISABLED_GROUP_ERROR_TEXT,
    )


def validate_disabled_tunnel_scenario(
    paths: RuntimePaths,
    ports: Ports,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> None:
    assert_single_tunnel_enabled(paths.db_path, expected=0)
    wait_log_contains(paths.frps_log_path, "frpc control login succeeded", timeout_seconds, processes)
    wait_log_contains(paths.frps_log_path, "config acknowledged", timeout_seconds, processes)
    wait_log_contains(paths.frpc_log_path, "登录成功", timeout_seconds, processes)
    wait_log_contains(paths.frpc_log_path, "领取配置", timeout_seconds, processes)

    deadline = time.time() + min(timeout_seconds, NEGATIVE_STABILITY_WINDOW_SECONDS)
    while time.time() < deadline:
        ensure_processes_alive(processes)
        frps_log = read_log_text(paths.frps_log_path)
        if "frpc control login failed" in frps_log:
            raise RuntimeError("disabled_tunnel unexpectedly failed frpc login")
        if "tcp tunnel listener ready" in frps_log:
            raise RuntimeError("disabled_tunnel unexpectedly started remote listener")
        if tcp_connectable("127.0.0.1", ports.remote, timeout_seconds=0.25):
            raise RuntimeError(
                f"disabled_tunnel unexpectedly exposed remote listener on 127.0.0.1:{ports.remote}",
            )
        time.sleep(0.25)


def validate_local_unavailable_scenario(
    paths: RuntimePaths,
    ports: Ports,
    payload: bytes,
    timeout_seconds: float,
    processes: list[ManagedProcess],
    observations: RunObservations,
) -> None:
    assert_single_tunnel_enabled(paths.db_path, expected=1)
    wait_log_contains(paths.frps_log_path, "frpc control login succeeded", timeout_seconds, processes)
    wait_log_contains(paths.frps_log_path, "config acknowledged", timeout_seconds, processes)
    wait_log_contains(paths.frpc_log_path, "登录成功", timeout_seconds, processes)
    wait_log_contains(paths.frpc_log_path, "领取配置", timeout_seconds, processes)
    wait_log_contains(paths.frps_log_path, "tcp tunnel listener ready", timeout_seconds, processes)

    frps_log = read_log_text(paths.frps_log_path)
    if "frpc control login failed" in frps_log:
        raise RuntimeError("local_unavailable unexpectedly failed frpc login")

    attempt = run_external_client_expect_failure("127.0.0.1", ports.remote, payload, timeout_seconds)
    observations.external_attempt = attempt
    try:
        wait_log_contains(paths.frps_log_path, "tcp work stream open failed", timeout_seconds, processes)
        wait_log_contains(paths.frpc_log_path, "连接内网失败", timeout_seconds, processes)
    except Exception as exc:
        raise RuntimeError(
            f"local_unavailable missing current tcp work dial failure logs; {describe_external_attempt(attempt)}"
        ) from exc

    if attempt.response:
        raise RuntimeError(
            f"local_unavailable unexpectedly returned payload bytes: {attempt.response!r}; {describe_external_attempt(attempt)}",
        )
    if attempt.timed_out:
        raise RuntimeError(f"local_unavailable external client timed out waiting for failure; {describe_external_attempt(attempt)}")
    if attempt.send_error is None and attempt.recv_error is None and not attempt.connection_closed:
        raise RuntimeError(
            "local_unavailable external connection stayed open without response or close; "
            f"{describe_external_attempt(attempt)}",
        )


def validate_hot_reload_scenario(
    paths: RuntimePaths,
    ports: Ports,
    initial_echo_handle: EchoServerHandle,
    reload_echo_handle: EchoServerHandle,
    payload: bytes,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> None:
    wait_log_count_at_least(paths.frps_log_path, "config acknowledged", 1, timeout_seconds, processes)
    wait_log_count_at_least(paths.frpc_log_path, "领取配置", 1, timeout_seconds, processes)
    wait_log_count_at_least(paths.frps_log_path, "tcp tunnel listener ready", 1, timeout_seconds, processes)

    initial_ack_count = count_log_occurrences(paths.frps_log_path, "config acknowledged")
    initial_apply_count = count_log_occurrences(paths.frpc_log_path, "领取配置")
    initial_listener_count = count_log_occurrences(paths.frps_log_path, "tcp tunnel listener ready")

    first_payload = payload + b"-before"
    second_payload = payload + b"-after"
    public_conn = socket.create_connection(("127.0.0.1", ports.remote), timeout=timeout_seconds)
    try:
        public_conn.settimeout(timeout_seconds)
        first_response = run_external_client_exchange(public_conn, first_payload)
        if first_response != first_payload:
            raise RuntimeError(f"hot_reload first echo mismatch: sent {first_payload!r}, received {first_response!r}")

        wait_for_echo_payload(initial_echo_handle, first_payload, min(timeout_seconds, 10.0))

        base_url = f"http://127.0.0.1:{ports.management}"
        opener = login_management_session(base_url, MANAGEMENT_SECRET)
        try:
            tunnel_id, group_id = load_tunnel_record(paths.db_path, "e2e-tcp")
            patch_single_tunnel_via_management(
                opener,
                base_url,
                tunnel_id,
                group_id,
                "e2e-tcp",
                "tcp",
                ports.reloaded_remote,
                ports.reloaded_echo,
            )
            assert_single_tunnel_mapping(paths.db_path, "e2e-tcp", ports.reloaded_remote, ports.reloaded_echo)
        finally:
            logout_management_session(opener, base_url)

        wait_log_count_at_least(paths.frps_log_path, "config acknowledged", initial_ack_count + 1, timeout_seconds, processes)
        wait_log_count_at_least(paths.frpc_log_path, "领取配置", initial_apply_count + 1, timeout_seconds, processes)
        wait_log_count_at_least(
            paths.frps_log_path,
            "tcp tunnel listener ready",
            initial_listener_count + 1,
            timeout_seconds,
            processes,
        )
        wait_log_contains(paths.frpc_log_path, "+0 ~1 -0", timeout_seconds, processes)

        wait_for_tcp_connection_close(public_conn, timeout_seconds)
        wait_for_tcp_port_close("127.0.0.1", ports.remote, timeout_seconds, processes)

        second_response = run_external_client("127.0.0.1", ports.reloaded_remote, second_payload, timeout_seconds)
        if second_response != second_payload:
            raise RuntimeError(f"hot_reload second echo mismatch: sent {second_payload!r}, received {second_response!r}")

        wait_for_echo_payload(reload_echo_handle, second_payload, min(timeout_seconds, 10.0))
        if second_payload in initial_echo_handle.server.snapshot():
            raise RuntimeError("hot_reload unexpectedly delivered the second payload to the old tcp target")
    finally:
        public_conn.close()


def validate_auth_rejection_scenario(
    scenario: str,
    paths: RuntimePaths,
    ports: Ports,
    timeout_seconds: float,
    processes: list[ManagedProcess],
    frpc_log_level: str,
    error_code: int,
    error_text: str,
) -> None:
    frps_processes = [process for process in processes if process.name == "frps"]
    frpc_processes = [process for process in processes if process.name != "frps"]

    wait_log_contains(paths.frps_log_path, "frpc control login failed", timeout_seconds, frps_processes)
    wait_log_contains(paths.frps_log_path, error_text, timeout_seconds, frps_processes)
    # 产品信息密度约定：info 级每次断线只留一行“重连 frps 中...”，错误细节进 debug。
    wait_log_contains(paths.frpc_log_path, "重连 frps 中...", timeout_seconds, [])
    if frpc_log_level == "debug":
        # 仅当调用者显式指定 debug 时，才额外校验控制会话失败的完整错误文本。
        wait_log_contains(paths.frpc_log_path, f"frps error {error_code}: {error_text}", timeout_seconds, [])

    # 当前产品语义：控制会话失败后 frpc 不会退出，而是固定 5s 重试。
    # 因此不再等待 frpc 退出，改为观察一个覆盖一次重试的负向窗口。
    negative_window_seconds = max(min(timeout_seconds, NEGATIVE_STABILITY_WINDOW_SECONDS), 6.0)
    deadline = time.time() + negative_window_seconds
    while time.time() < deadline:
        ensure_processes_alive(frps_processes)
        for process in frpc_processes:
            return_code = process.popen.poll()
            if return_code is not None:
                raise RuntimeError(f"{scenario} unexpectedly exited frpc, return code {return_code}")
        frps_log = read_log_text(paths.frps_log_path)
        if "frpc control login succeeded" in frps_log:
            raise RuntimeError(f"{scenario} unexpectedly authenticated")
        if "tcp tunnel listener ready" in frps_log:
            raise RuntimeError(f"{scenario} unexpectedly started remote listener")
        if tcp_connectable("127.0.0.1", ports.remote, timeout_seconds=0.25):
            raise RuntimeError(f"{scenario} unexpectedly exposed remote listener on 127.0.0.1:{ports.remote}")
        # 窗口内出现下一次重连尝试（debug 下会附带错误细节）属于 5s 重试的预期行为，无需判失败。
        time.sleep(0.25)


def assert_single_tunnel_enabled(db_path: Path, expected: int) -> None:
    with closing(sqlite3.connect(db_path, timeout=5.0)) as conn:
        row = conn.execute(
            "SELECT enabled FROM tunnels WHERE name = ?",
            ("e2e-tcp",),
        ).fetchone()
    if row is None:
        raise RuntimeError("expected e2e-tcp tunnel row to exist")
    actual = int(row[0])
    if actual != expected:
        raise RuntimeError(f"expected e2e-tcp tunnel enabled={expected}, got {actual}")


def describe_external_attempt(attempt: ExternalClientAttempt) -> str:
    return (
        f"send_error={attempt.send_error!r} "
        f"response_len={len(attempt.response)} "
        f"response_preview={preview_bytes(attempt.response)} "
        f"recv_error={attempt.recv_error!r} "
        f"connection_closed={attempt.connection_closed} "
        f"timed_out={attempt.timed_out}"
    )


def scenario_expectation_summary(scenario: str) -> str:
    expectations = {
        "happy_path": "frpc login succeeds, frps exposes the remote listener, and the external client receives an exact echo of the payload",
        "bad_token": "frpc login is rejected during authentication and frps never exposes the remote listener",
        "disabled_group": "the proxy group is disabled, frpc login is rejected, and frps never exposes the remote listener",
        "disabled_tunnel": "frpc login and config apply succeed, but the disabled tunnel never exposes the remote listener",
        "local_unavailable": "frpc login and remote listener succeed, then a real stream.open is rejected because the local target is unavailable and no echo payload is returned",
        "hot_reload": "frpc completes a second config.push/config.ack cycle, the old tcp runtime is closed, and external traffic reaches the reloaded target",
        "rate_limit_independent": "two tcp tunnels bind to one independent rate policy, each tunnel is limited, and concurrent traffic does not share one bucket",
        "rate_limit_shared": "two tcp tunnels bind to one shared rate policy and concurrent traffic competes for one shared bucket",
        "rate_limit_reload": "an existing tcp rate policy is updated online and frps applies the slower limit without changing the tunnel mapping",
    }
    try:
        return expectations[scenario]
    except KeyError as exc:
        raise ValueError(f"unsupported scenario: {scenario}") from exc


def scenario_actual_summary(
    scenario: str,
    paths: RuntimePaths,
    processes: list[ManagedProcess],
    observations: RunObservations,
) -> str:
    frps_log = read_log_text(paths.frps_log_path)
    frpc_log = read_log_text(paths.frpc_log_path)
    group_enabled, tunnel_enabled = read_seed_flags(paths.db_path)
    rate_policy_count, rate_policy_binding_count = read_rate_policy_counts(paths.db_path)
    parts = [
        f"group_enabled={group_enabled}",
        f"tunnel_enabled={tunnel_enabled}",
        f"rate_policy_count={rate_policy_count}",
        f"rate_policy_binding_count={rate_policy_binding_count}",
        f"frps_login_failed={'frpc control login failed' in frps_log}",
        f"frps_login_succeeded={'frpc control login succeeded' in frps_log}",
        f"frps_config_ack={'config acknowledged' in frps_log}",
        f"frps_listener_ready={'tcp tunnel listener ready' in frps_log}",
        f"frps_tcp_work_open_failed={'tcp work stream open failed' in frps_log}",
        f"frpc_login_succeeded={'登录成功' in frpc_log}",
        f"frpc_config_applied={'领取配置' in frpc_log}",
        f"frpc_local_dial_failed={'连接内网失败' in frpc_log}",
        f"processes={summarize_process_states(processes)}",
    ]

    error_text = scenario_expected_error_text(scenario)
    if error_text is not None:
        parts.append(f"expected_error_in_frps_log={error_text in frps_log}")
        parts.append(f"expected_error_in_frpc_log={error_text in frpc_log}")

    if observations.external_attempt is not None:
        parts.append(f"external_attempt=({describe_external_attempt(observations.external_attempt)})")
    elif scenario == "local_unavailable":
        parts.append("external_attempt=not_recorded")

    return "; ".join(parts)


def scenario_expected_error_text(scenario: str) -> str | None:
    if scenario == "bad_token":
        return BAD_TOKEN_ERROR_TEXT
    if scenario == "disabled_group":
        return DISABLED_GROUP_ERROR_TEXT
    return None


def read_seed_flags(db_path: Path) -> tuple[str, str]:
    if not db_path.exists():
        return ("unknown", "unknown")

    try:
        with closing(sqlite3.connect(db_path, timeout=1.0)) as conn:
            group_row = conn.execute(
                "SELECT enabled FROM proxy_groups WHERE name = ? ORDER BY id DESC LIMIT 1",
                ("e2e-group",),
            ).fetchone()
            tunnel_row = conn.execute(
                "SELECT enabled FROM tunnels WHERE name = ? ORDER BY id DESC LIMIT 1",
                ("e2e-tcp",),
            ).fetchone()
    except sqlite3.Error:
        return ("unknown", "unknown")

    group_enabled = "missing" if group_row is None else str(int(group_row[0]))
    tunnel_enabled = "missing" if tunnel_row is None else str(int(tunnel_row[0]))
    return (group_enabled, tunnel_enabled)


def read_rate_policy_counts(db_path: Path) -> tuple[str, str]:
    if not db_path.exists():
        return ("unknown", "unknown")

    try:
        with closing(sqlite3.connect(db_path, timeout=1.0)) as conn:
            policy_row = conn.execute("SELECT COUNT(1) FROM rate_policies").fetchone()
            binding_row = conn.execute("SELECT COUNT(1) FROM rate_policy_bindings").fetchone()
    except sqlite3.Error:
        return ("unknown", "unknown")

    policy_count = "unknown" if policy_row is None else str(int(policy_row[0]))
    binding_count = "unknown" if binding_row is None else str(int(binding_row[0]))
    return (policy_count, binding_count)


def summarize_process_states(processes: list[ManagedProcess]) -> str:
    if not processes:
        return "none"

    states: list[str] = []
    for process in processes:
        return_code = process.popen.poll()
        if return_code is None:
            states.append(f"{process.name}=running")
        else:
            states.append(f"{process.name}=exit({return_code})")
    return ",".join(states)


def preview_bytes(data: bytes, limit: int = 48) -> str:
    if not data:
        return "b''"

    preview = repr(data[:limit])
    if len(data) > limit:
        preview += "..."
    return preview


def cleanup(
    processes: list[ManagedProcess],
    echo_handles: list[EchoServerHandle],
    temp_root: Path,
    keep_temp: bool,
) -> None:
    for echo_handle in reversed(echo_handles):
        echo_handle.server.shutdown()
        echo_handle.server.server_close()
        echo_handle.thread.join(timeout=5.0)

    for process in reversed(processes):
        terminate_process(process)

    if not keep_temp:
        try:
            shutil.rmtree(temp_root)
        except OSError as exc:
            print(f"[warn] could not remove temporary directory {temp_root}: {exc}", file=sys.stderr)


def format_ports(ports: Ports) -> str:
    return (
        f"control_port={ports.control} "
        f"management_port={ports.management} "
        f"remote_port={ports.remote} "
        f"echo_port={ports.echo} "
        f"reloaded_remote_port={ports.reloaded_remote} "
        f"reloaded_echo_port={ports.reloaded_echo}"
    )


if __name__ == "__main__":
    sys.exit(main())

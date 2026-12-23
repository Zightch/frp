from __future__ import annotations

import hashlib
import http.cookiejar
import json
import sqlite3
import urllib.error
import urllib.request
from contextlib import closing
from dataclasses import dataclass
from pathlib import Path

from e2e_common import ManagedProcess, count_log_occurrences, wait_log_count_at_least
from e2e_workspace import RuntimePaths


@dataclass(frozen=True)
class HTTPResult:
    status: int
    body: bytes
    headers: dict[str, str]


def perform_request(
    opener: urllib.request.OpenerDirector,
    method: str,
    url: str,
    payload: dict[str, object] | None,
    expected_status: int,
) -> HTTPResult:
    headers: dict[str, str] = {}
    data: bytes | None = None
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"

    request = urllib.request.Request(url, data=data, method=method, headers=headers)
    try:
        response = opener.open(request, timeout=5.0)
        with response:
            body = response.read()
            status = response.status
            response_headers = {key.lower(): value for key, value in response.headers.items()}
    except urllib.error.HTTPError as exc:
        with exc:
            body = exc.read()
            status = exc.code
            response_headers = {key.lower(): value for key, value in exc.headers.items()}

    if status != expected_status:
        raise RuntimeError(
            f"unexpected status for {method} {url}: got {status} want {expected_status} "
            f"body={body.decode('utf-8', errors='replace')}"
        )

    return HTTPResult(status=status, body=body, headers=response_headers)


def request_json(
    opener: urllib.request.OpenerDirector,
    method: str,
    url: str,
    payload: dict[str, object] | None = None,
    expected_status: int = 200,
) -> dict[str, object]:
    result = perform_request(opener, method, url, payload, expected_status)
    if not result.body:
        return {}
    decoded = json.loads(result.body.decode("utf-8"))
    if not isinstance(decoded, dict):
        raise RuntimeError(f"expected JSON object from {method} {url}, got {type(decoded).__name__}")
    return decoded


def sha256_hex(value: str) -> str:
    return hashlib.sha256(value.encode("utf-8")).hexdigest()


def build_management_proof(key_hash: str, salt: str) -> str:
    return hashlib.sha256((key_hash + salt).encode("utf-8")).hexdigest()


def login_management_session(base_url: str, secret: str, *, initialize: bool = True) -> urllib.request.OpenerDirector:
    cookie_jar = http.cookiejar.CookieJar()
    opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(cookie_jar))
    key_hash = sha256_hex(secret)

    if initialize:
        init_result = request_json(
            opener,
            "POST",
            f"{base_url}/api/v1/auth/init",
            payload={"key_hash": key_hash},
            expected_status=201,
        )
        if init_result.get("initialized") is not True:
            raise RuntimeError(f"management auth init returned unexpected payload: {init_result!r}")

    challenge = request_json(opener, "POST", f"{base_url}/api/v1/auth/challenge", expected_status=200)
    challenge_id = str(challenge.get("challenge_id") or "").strip()
    salt = str(challenge.get("salt") or "").strip()
    if not challenge_id or not salt:
        raise RuntimeError(f"invalid management auth challenge payload: {challenge!r}")

    login_result = request_json(
        opener,
        "POST",
        f"{base_url}/api/v1/auth/login",
        payload={
            "challenge_id": challenge_id,
            "proof": build_management_proof(key_hash, salt),
        },
        expected_status=200,
    )
    if login_result.get("authenticated") is not True:
        raise RuntimeError(f"management auth login returned unexpected payload: {login_result!r}")
    if not list(cookie_jar):
        raise RuntimeError("management auth login did not produce a session cookie")

    return opener


def logout_management_session(opener: urllib.request.OpenerDirector, base_url: str) -> None:
    try:
        request_json(
            opener,
            "POST",
            f"{base_url}/api/v1/auth/logout",
            expected_status=200,
        )
    except RuntimeError:
        return


def load_tunnel_record(db_path: Path, tunnel_name: str) -> tuple[int, int]:
    with closing(sqlite3.connect(db_path, timeout=5.0)) as conn:
        row = conn.execute(
            "SELECT id, group_id FROM tunnels WHERE name = ? ORDER BY id DESC LIMIT 1",
            (tunnel_name,),
        ).fetchone()
    if row is None:
        raise RuntimeError(f"tunnel row not found for {tunnel_name!r}")
    return (int(row[0]), int(row[1]))


def patch_range_tunnel_via_management(
    opener: urllib.request.OpenerDirector,
    base_url: str,
    tunnel_id: int,
    group_id: int,
    tunnel_name: str,
    protocol_name: str,
    remote_start: int,
    remote_end: int,
    local_start: int,
    local_end: int,
) -> None:
    request_json(
        opener,
        "PATCH",
        f"{base_url}/api/v1/tunnels/{tunnel_id}",
        payload={
            "group_id": group_id,
            "name": tunnel_name,
            "protocol": protocol_name,
            "remote_type": "range",
            "remote_start": remote_start,
            "remote_end": remote_end,
            "local_host": "127.0.0.1",
            "local_start": local_start,
            "local_end": local_end,
            "enabled": True,
        },
        expected_status=200,
    )


def assert_tunnel_mapping(
    db_path: Path,
    tunnel_name: str,
    expected_remote_start: int,
    expected_remote_end: int,
    expected_local_start: int,
    expected_local_end: int,
) -> None:
    with closing(sqlite3.connect(db_path, timeout=5.0)) as conn:
        row = conn.execute(
            """
            SELECT remote_start, remote_end, local_start, local_end
            FROM tunnels
            WHERE name = ?
            ORDER BY id DESC
            LIMIT 1
            """,
            (tunnel_name,),
        ).fetchone()
    if row is None:
        raise RuntimeError(f"tunnel row not found for {tunnel_name!r}")

    actual = tuple(int(value) for value in row)
    expected = (
        expected_remote_start,
        expected_remote_end,
        expected_local_start,
        expected_local_end,
    )
    if actual != expected:
        raise RuntimeError(f"{tunnel_name} mapping mismatch: got {actual!r} want {expected!r}")


def patch_single_tunnel_via_management(
    opener: urllib.request.OpenerDirector,
    base_url: str,
    tunnel_id: int,
    group_id: int,
    tunnel_name: str,
    protocol_name: str,
    remote_port: int,
    local_port: int,
) -> None:
    request_json(
        opener,
        "PATCH",
        f"{base_url}/api/v1/tunnels/{tunnel_id}",
        payload={
            "group_id": group_id,
            "name": tunnel_name,
            "protocol": protocol_name,
            "remote_type": "single",
            "remote_start": remote_port,
            "remote_end": remote_port,
            "local_host": "127.0.0.1",
            "local_start": local_port,
            "local_end": local_port,
            "enabled": True,
        },
        expected_status=200,
    )


def assert_single_tunnel_mapping(db_path: Path, tunnel_name: str, expected_remote: int, expected_local: int) -> None:
    assert_tunnel_mapping(
        db_path, tunnel_name, expected_remote, expected_remote, expected_local, expected_local,
    )


def create_rate_policy(
    opener: urllib.request.OpenerDirector,
    base_url: str,
    *,
    name: str,
    mode: str,
    downlink_value: int,
    downlink_unit: str,
    uplink_value: int,
    uplink_unit: str,
) -> int:
    response = request_json(
        opener,
        "POST",
        f"{base_url}/api/v1/rate-policies",
        payload={
            "name": name,
            "mode": mode,
            "downlink": {"value": downlink_value, "unit": downlink_unit},
            "uplink": {"value": uplink_value, "unit": uplink_unit},
        },
        expected_status=201,
    )
    item = response.get("item")
    if not isinstance(item, dict) or int(item.get("id") or 0) <= 0:
        raise RuntimeError(f"unexpected create rate policy payload: {response!r}")
    return int(item["id"])


def update_rate_policy(
    opener: urllib.request.OpenerDirector,
    base_url: str,
    policy_id: int,
    *,
    name: str,
    mode: str,
    downlink_value: int,
    downlink_unit: str,
    uplink_value: int,
    uplink_unit: str,
) -> None:
    request_json(
        opener,
        "PATCH",
        f"{base_url}/api/v1/rate-policies/{policy_id}",
        payload={
            "name": name,
            "mode": mode,
            "downlink": {"value": downlink_value, "unit": downlink_unit},
            "uplink": {"value": uplink_value, "unit": uplink_unit},
        },
        expected_status=200,
    )


def set_rate_policy_tunnels(
    opener: urllib.request.OpenerDirector,
    base_url: str,
    policy_id: int,
    tunnel_ids: list[int],
) -> None:
    request_json(
        opener,
        "PUT",
        f"{base_url}/api/v1/rate-policies/{policy_id}/bindings",
        payload={"tunnel_ids": tunnel_ids},
        expected_status=200,
    )


def apply_rate_policy_to_tunnels(
    paths: RuntimePaths,
    management_port: int,
    secret: str,
    tunnel_names: tuple[str, ...],
    *,
    name: str,
    mode: str,
    downlink_value: int,
    downlink_unit: str,
    uplink_value: int,
    uplink_unit: str,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> int:
    base_url = f"http://127.0.0.1:{management_port}"
    opener = login_management_session(base_url, secret)
    initial_ack_count = count_log_occurrences(paths.frps_log_path, "config acknowledged")
    initial_apply_count = count_log_occurrences(paths.frpc_log_path, "领取配置")
    try:
        policy_id = create_rate_policy(
            opener,
            base_url,
            name=name,
            mode=mode,
            downlink_value=downlink_value,
            downlink_unit=downlink_unit,
            uplink_value=uplink_value,
            uplink_unit=uplink_unit,
        )
        tunnel_ids: list[int] = []
        for tunnel_name in tunnel_names:
            tunnel_id, _ = load_tunnel_record(paths.db_path, tunnel_name)
            tunnel_ids.append(tunnel_id)
        set_rate_policy_tunnels(opener, base_url, policy_id, tunnel_ids)

        expected_refreshes = 1 if tunnel_ids else 0
        wait_log_count_at_least(
            paths.frps_log_path,
            "config acknowledged",
            initial_ack_count + expected_refreshes,
            timeout_seconds,
            processes,
        )
        wait_log_count_at_least(
            paths.frpc_log_path,
            "领取配置",
            initial_apply_count + expected_refreshes,
            timeout_seconds,
            processes,
        )
        return policy_id
    finally:
        logout_management_session(opener, base_url)


def update_rate_policy_and_wait(
    paths: RuntimePaths,
    management_port: int,
    secret: str,
    policy_id: int,
    *,
    name: str,
    mode: str,
    downlink_value: int,
    downlink_unit: str,
    uplink_value: int,
    uplink_unit: str,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> None:
    base_url = f"http://127.0.0.1:{management_port}"
    opener = login_management_session(base_url, secret, initialize=False)
    initial_ack_count = count_log_occurrences(paths.frps_log_path, "config acknowledged")
    initial_apply_count = count_log_occurrences(paths.frpc_log_path, "领取配置")
    try:
        update_rate_policy(
            opener,
            base_url,
            policy_id,
            name=name,
            mode=mode,
            downlink_value=downlink_value,
            downlink_unit=downlink_unit,
            uplink_value=uplink_value,
            uplink_unit=uplink_unit,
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
    finally:
        logout_management_session(opener, base_url)

from __future__ import annotations

import socket
import time

from e2e_management import (
    login_management_session,
    logout_management_session,
    perform_request,
    request_json,
)
from e2e_single import Ports
from e2e_tcp_echo import run_external_client_exchange


def validate_diagnostics_scenario(
    ports: Ports,
    secret: str,
    timeout_seconds: float,
) -> None:
    base_url = f"http://127.0.0.1:{ports.management}"
    opener = login_management_session(base_url, secret)
    try:
        with socket.create_connection(("127.0.0.1", ports.remote), timeout=timeout_seconds) as conn:
            conn.settimeout(timeout_seconds)
            host, port = conn.getsockname()
            client_addr = f"{host}:{port}"
            probe = b"diagnostics-probe"
            if run_external_client_exchange(conn, probe) != probe:
                raise RuntimeError("diagnostics client did not receive its probe echo")

            deadline = time.monotonic() + timeout_seconds
            group_id = 0
            while time.monotonic() < deadline and group_id == 0:
                groups = request_json(
                    opener,
                    "GET",
                    f"{base_url}/api/v1/diagnostics/groups",
                    expected_status=200,
                )
                for item in groups.get("items") or []:
                    if item.get("online") is True:
                        group_id = int(item.get("group_id") or 0)
                        break
                if group_id == 0:
                    time.sleep(0.2)
            if group_id == 0:
                raise RuntimeError("diagnostics did not report the logged-in group as online")

            connection: dict[str, object] | None = None
            while time.monotonic() < deadline and connection is None:
                payload = request_json(
                    opener,
                    "GET",
                    f"{base_url}/api/v1/diagnostics/groups/{group_id}/connections",
                    expected_status=200,
                )
                connections = payload.get("connections") or []
                for candidate in connections:
                    if (
                        candidate.get("client_addr") == client_addr
                        and int(candidate.get("bytes_to_backend") or 0) >= len(probe)
                    ):
                        connection = candidate
                        break
                if connection is not None:
                    break
                time.sleep(0.2)
            if connection is None:
                raise RuntimeError("diagnostics did not report the live connection")

            key = str(connection.get("key") or "")
            if not key:
                raise RuntimeError(f"diagnostics connection key is empty: {connection!r}")

            started = request_json(
                opener,
                "POST",
                f"{base_url}/api/v1/diagnostics/connections/{key}/captures",
                expected_status=201,
            )
            capture = started.get("item")
            if not isinstance(capture, dict):
                raise RuntimeError(f"diagnostics capture response is invalid: {started!r}")
            capture_id = int(capture.get("id") or 0)
            if capture_id <= 0:
                raise RuntimeError(f"diagnostics capture id is invalid: {capture!r}")

            captured = b"diagnostics-capture-payload"
            if run_external_client_exchange(conn, captured) != captured:
                raise RuntimeError("diagnostics client did not receive the captured echo")

            time.sleep(1.2)
            stopped = request_json(
                opener,
                "POST",
                f"{base_url}/api/v1/diagnostics/captures/{capture_id}/stop",
                expected_status=200,
            )
            stopped_item = stopped.get("item")
            if not isinstance(stopped_item, dict):
                raise RuntimeError(f"diagnostics capture stop response is invalid: {stopped!r}")
            if int(stopped_item.get("packet_count") or 0) < 2:
                raise RuntimeError(f"diagnostics capture recorded no packets: {stopped_item!r}")

            downloaded = perform_request(
                opener,
                "GET",
                f"{base_url}/api/v1/diagnostics/captures/{capture_id}/download",
                None,
                200,
            )
            if not downloaded.body.startswith(b"\x1f\x8b"):
                raise RuntimeError("diagnostics capture download is not gzip data")

            request_json(
                opener,
                "DELETE",
                f"{base_url}/api/v1/diagnostics/captures/{capture_id}",
                expected_status=200,
            )
            after_delete = request_json(
                opener,
                "GET",
                f"{base_url}/api/v1/diagnostics/captures",
                expected_status=200,
            )
            for item in after_delete.get("items") or []:
                if int(item.get("id") or 0) == capture_id:
                    raise RuntimeError("diagnostics capture record was not deleted")
    finally:
        logout_management_session(opener, base_url)

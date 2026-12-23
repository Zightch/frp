from __future__ import annotations

import socket
import threading
import time
from dataclasses import dataclass
from socketserver import BaseRequestHandler, ThreadingMixIn, TCPServer


@dataclass
class EchoServerHandle:
    server: "ThreadedEchoServer"
    thread: threading.Thread


@dataclass(frozen=True)
class ExternalClientAttempt:
    send_error: str | None
    response: bytes
    recv_error: str | None
    connection_closed: bool
    timed_out: bool


class ThreadedEchoServer(ThreadingMixIn, TCPServer):
    allow_reuse_address = True
    daemon_threads = True

    def __init__(self, server_address: tuple[str, int], handler_class: type[BaseRequestHandler]) -> None:
        super().__init__(server_address, handler_class)
        self._payload_lock = threading.Lock()
        self._received_payloads: list[bytes] = []

    def record_payload(self, payload: bytes) -> None:
        with self._payload_lock:
            self._received_payloads.append(payload)

    def snapshot(self) -> list[bytes]:
        with self._payload_lock:
            return list(self._received_payloads)


class EchoRequestHandler(BaseRequestHandler):
    def handle(self) -> None:
        while True:
            try:
                payload = self.request.recv(65535)
            except OSError:
                return
            if not payload:
                return
            server = self.server
            if isinstance(server, ThreadedEchoServer):
                server.record_payload(payload)
            try:
                self.request.sendall(payload)
            except OSError:
                return


def run_echo_server(host: str, port: int) -> EchoServerHandle:
    server = ThreadedEchoServer((host, port), EchoRequestHandler)
    thread = threading.Thread(target=server.serve_forever, name="echo-server", daemon=True)
    thread.start()
    return EchoServerHandle(server=server, thread=thread)


def run_external_client(host: str, port: int, payload: bytes, timeout_seconds: float) -> bytes:
    with socket.create_connection((host, port), timeout=timeout_seconds) as conn:
        conn.settimeout(timeout_seconds)
        return run_external_client_exchange(conn, payload)


def run_external_client_exchange(conn: socket.socket, payload: bytes) -> bytes:
    response = bytearray()
    conn.sendall(payload)
    while len(response) < len(payload):
        chunk = conn.recv(65535)
        if not chunk:
            break
        response.extend(chunk)
    return bytes(response)


def run_external_client_expect_failure(
    host: str,
    port: int,
    payload: bytes,
    timeout_seconds: float,
) -> ExternalClientAttempt:
    response = bytearray()
    send_error: str | None = None
    recv_error: str | None = None
    connection_closed = False
    timed_out = False

    with socket.create_connection((host, port), timeout=timeout_seconds) as conn:
        conn.settimeout(min(timeout_seconds, 1.0))
        try:
            conn.sendall(payload)
        except OSError as exc:
            send_error = str(exc)
            return ExternalClientAttempt(
                send_error=send_error,
                response=bytes(response),
                recv_error=recv_error,
                connection_closed=connection_closed,
                timed_out=timed_out,
            )

        deadline = time.monotonic() + timeout_seconds
        while time.monotonic() < deadline:
            try:
                chunk = conn.recv(65535)
            except socket.timeout:
                continue
            except OSError as exc:
                recv_error = str(exc)
                break

            if not chunk:
                connection_closed = True
                break

            response.extend(chunk)
            if len(response) >= len(payload):
                break
        else:
            timed_out = True

    return ExternalClientAttempt(
        send_error=send_error,
        response=bytes(response),
        recv_error=recv_error,
        connection_closed=connection_closed,
        timed_out=timed_out,
    )


def wait_for_echo_payload(handle: EchoServerHandle, payload: bytes, timeout_seconds: float) -> None:
    deadline = time.monotonic() + timeout_seconds
    while time.monotonic() < deadline:
        if payload in handle.server.snapshot():
            return
        time.sleep(0.05)

    raise TimeoutError(f"tcp echo server did not observe payload in time: {payload!r}")

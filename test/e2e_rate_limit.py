from __future__ import annotations

import time
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass

from e2e_common import ManagedProcess, TimedRoundTrip, make_sized_payload, run_public_udp_client
from e2e_management import apply_rate_policy_to_tunnels, update_rate_policy_and_wait
from e2e_single import Ports
from e2e_tcp_echo import run_external_client
from e2e_workspace import RuntimePaths


@dataclass(frozen=True)
class RateProfile:
    payload_bytes: int
    fast_megabits: int
    slow_value: int
    slow_unit: str
    independent_seconds: tuple[float, float]
    shared_seconds: tuple[float, float]
    fast_max_seconds: float
    slow_min_seconds: float


PROFILES = {
    "tcp": RateProfile(
        payload_bytes=512 * 1024, fast_megabits=8, slow_value=1, slow_unit="M",
        independent_seconds=(2.0, 5.5), shared_seconds=(5.0, 9.0),
        fast_max_seconds=1.5, slow_min_seconds=2.2,
    ),
    "udp": RateProfile(
        payload_bytes=60 * 1024, fast_megabits=1, slow_value=256, slow_unit="K",
        independent_seconds=(1.2, 3.5), shared_seconds=(3.0, 6.5),
        fast_max_seconds=0.8, slow_min_seconds=1.4,
    ),
}


def round_trip(protocol: str, port: int, payload: bytes, timeout_seconds: float) -> TimedRoundTrip:
    client = run_external_client if protocol == "tcp" else run_public_udp_client
    start = time.perf_counter()
    response = client("127.0.0.1", port, payload, timeout_seconds)
    elapsed = time.perf_counter() - start
    if response != payload:
        raise RuntimeError(f"{protocol} rate limit returned mismatched payload on port {port}")
    return TimedRoundTrip(response=response, elapsed_seconds=elapsed)


def run_rate_limit_scenario(
    protocol: str,
    scenario: str,
    paths: RuntimePaths,
    ports: Ports,
    secret: str,
    payload_seed: bytes,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    profile = PROFILES[protocol]
    tunnel = f"e2e-{protocol}"
    mode = scenario.removeprefix("rate_limit_")
    if mode == "reload":
        return run_rate_limit_reload(
            protocol, paths, ports, secret, payload_seed, timeout_seconds, processes,
        )

    minimum, maximum = {"shared": profile.shared_seconds, "independent": profile.independent_seconds}[mode]
    apply_rate_policy_to_tunnels(
        paths, ports.management, secret, (tunnel, tunnel + "-b"),
        name=f"{tunnel}-{mode}",
        mode=mode,
        downlink_value=profile.slow_value,
        downlink_unit=profile.slow_unit,
        uplink_value=profile.slow_value,
        uplink_unit=profile.slow_unit,
        timeout_seconds=timeout_seconds,
        processes=processes,
    )
    cases = (
        ("tunnel_a", ports.remote, make_sized_payload(payload_seed + f"-{mode}-a".encode(), profile.payload_bytes)),
        ("tunnel_b", ports.reloaded_remote, make_sized_payload(payload_seed + f"-{mode}-b".encode(), profile.payload_bytes)),
    )
    deadline = time.monotonic() + timeout_seconds
    while True:
        results, wall_seconds = run_concurrent_round_trips(protocol, cases, timeout_seconds)
        if wall_seconds >= minimum:
            break
        if time.monotonic() >= deadline:
            raise RuntimeError(f"{protocol} {scenario} was too fast: wall={wall_seconds:.3f}s, minimum={minimum:.3f}s")
        time.sleep(0.25)
    if wall_seconds > maximum:
        raise RuntimeError(f"{protocol} {scenario} took too long: wall={wall_seconds:.3f}s, maximum={maximum:.3f}s")

    if mode == "shared":
        steps = [
            f"bound two {protocol} tunnels to one shared rate policy",
            f"concurrent {protocol} traffic competed for one shared bucket",
        ]
    else:
        steps = [
            f"bound two {protocol} tunnels to one independent rate policy",
            f"each {protocol} tunnel observed the configured limit",
            f"concurrent {protocol} traffic did not compete for one shared bucket",
        ]
    return {
        "verified_steps": steps,
        "wall_seconds": round(wall_seconds, 3),
        "tunnel_a_elapsed_seconds": round(results["tunnel_a"].elapsed_seconds, 3),
        "tunnel_b_elapsed_seconds": round(results["tunnel_b"].elapsed_seconds, 3),
    }


def run_rate_limit_reload(
    protocol: str,
    paths: RuntimePaths,
    ports: Ports,
    secret: str,
    payload_seed: bytes,
    timeout_seconds: float,
    processes: list[ManagedProcess],
) -> dict[str, object]:
    profile = PROFILES[protocol]
    tunnel = f"e2e-{protocol}"
    policy_id = apply_rate_policy_to_tunnels(
        paths, ports.management, secret, (tunnel,),
        name=f"{tunnel}-reload",
        mode="independent",
        downlink_value=profile.fast_megabits,
        downlink_unit="M",
        uplink_value=profile.fast_megabits,
        uplink_unit="M",
        timeout_seconds=timeout_seconds,
        processes=processes,
    )
    payload = make_sized_payload(payload_seed + b"-reload", profile.payload_bytes)
    fast = round_trip(protocol, ports.remote, payload, timeout_seconds)
    if fast.elapsed_seconds > profile.fast_max_seconds:
        raise RuntimeError(f"{protocol} fast policy was slower than expected: elapsed={fast.elapsed_seconds:.3f}s")

    update_rate_policy_and_wait(
        paths, ports.management, secret, policy_id,
        name=f"{tunnel}-reload",
        mode="independent",
        downlink_value=profile.slow_value,
        downlink_unit=profile.slow_unit,
        uplink_value=profile.slow_value,
        uplink_unit=profile.slow_unit,
        timeout_seconds=timeout_seconds,
        processes=processes,
    )
    deadline = time.monotonic() + timeout_seconds
    while True:
        slow = round_trip(protocol, ports.remote, payload, timeout_seconds)
        if slow.elapsed_seconds >= profile.slow_min_seconds:
            break
        if time.monotonic() >= deadline:
            raise RuntimeError(f"{protocol} slow policy did not take effect: elapsed={slow.elapsed_seconds:.3f}s")
        time.sleep(0.25)

    if slow.elapsed_seconds <= fast.elapsed_seconds:
        raise RuntimeError(f"{protocol} rate_limit_reload did not get slower after policy update")
    return {
        "verified_steps": [
            f"bound one {protocol} tunnel to a fast rate policy",
            "updated the policy online to a slower rate",
            f"frps applied the slower {protocol} limit without changing the tunnel mapping",
        ],
        "fast_elapsed_seconds": round(fast.elapsed_seconds, 3),
        "slow_elapsed_seconds": round(slow.elapsed_seconds, 3),
    }


def run_concurrent_round_trips(
    protocol: str,
    cases: tuple[tuple[str, int, bytes], ...],
    timeout_seconds: float,
) -> tuple[dict[str, TimedRoundTrip], float]:
    with ThreadPoolExecutor(max_workers=len(cases), thread_name_prefix=f"{protocol}-rate-limit") as pool:
        start = time.perf_counter()
        futures = {
            name: pool.submit(round_trip, protocol, port, payload, timeout_seconds)
            for name, port, payload in cases
        }
        results = {name: future.result(timeout=timeout_seconds + 5.0) for name, future in futures.items()}
        return results, time.perf_counter() - start

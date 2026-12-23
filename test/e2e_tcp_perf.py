#!/usr/bin/env python3
from __future__ import annotations

import argparse
import datetime
import json
import sys
from dataclasses import asdict, dataclass
from pathlib import Path

from e2e_common import (
    ManagedProcess,
    TokenMaterial,
    build_token_material,
    dump_process_logs,
    init_sqlite_db,
    start_process,
    wait_http_ready,
    wait_log_contains,
    wait_sqlite_schema,
)
from e2e_perf import (
    Ports,
    ProcessSampler,
    allocate_ports,
    bootstrap_schema,
    cleanup,
    seed_entry_certificate,
    seed_runtime_data,
    wait_tcp_ready,
    write_frps_config,
)
from e2e_tcp_workload import (
    DEFAULT_TRANSFER_WRITE_BURST_CHUNKS,
    DEFAULT_TRANSFER_WRITE_BURST_PAUSE_MICROS,
    DEFAULT_TRANSFER_WRITE_CHUNK_BYTES,
    PerfTargetHandle,
    TransferPattern,
    build_skipped_stability_workload,
    run_perf_target_server,
    run_stability_workload,
    run_transfer_workload,
)
from e2e_workspace import build_or_resolve_binaries, build_or_resolve_binary, executable_name


DEFAULT_TIMEOUT_SECONDS = 30.0
DEFAULT_STABILITY_DURATION_SECONDS = 5.0
DEFAULT_STABILITY_CONCURRENCY = 64
DEFAULT_STABILITY_PAYLOAD_BYTES = 1024
DEFAULT_TRANSFER_CONCURRENCY = 4
DEFAULT_TRANSFER_BYTES_PER_CONNECTION = 8 * 1024 * 1024
PROCESS_SAMPLE_INTERVAL_SECONDS = 1.0


@dataclass(frozen=True)
class RuntimePaths:
    output_dir: Path
    data_dir: Path
    db_path: Path
    frps_config_path: Path
    frps_log_path: Path
    frpc_log_path: Path
    target_log_path: Path
    report_json_path: Path
    report_md_path: Path


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        description="Run a minimal TCP pressure benchmark against local frps/frpc to surface code-path failures.",
    )
    parser.add_argument("--frps-bin", help="Existing frps binary path. If omitted, build into the output directory.")
    parser.add_argument("--frpc-bin", help="Existing frpc binary path. If omitted, build into the output directory.")
    parser.add_argument(
        "--perf-target-bin",
        help="Existing Go perf target binary path. Only used when --target-mode=go.",
    )
    parser.add_argument(
        "--output-dir",
        help="Directory used for sqlite, logs, and reports. Default: test/tmp/perf-<timestamp>.",
    )
    parser.add_argument(
        "--target-mode",
        default="python",
        choices=("python", "go"),
        help="Perf target implementation. python keeps the in-process server; go uses a standalone Go target.",
    )
    parser.add_argument(
        "--timeout",
        type=float,
        default=DEFAULT_TIMEOUT_SECONDS,
        help=f"Timeout in seconds for readiness checks and socket operations. Default: {DEFAULT_TIMEOUT_SECONDS}.",
    )
    parser.add_argument(
        "--stability-duration",
        type=float,
        default=DEFAULT_STABILITY_DURATION_SECONDS,
        help=f"Seconds for the high-concurrency stability workload. Default: {DEFAULT_STABILITY_DURATION_SECONDS}.",
    )
    parser.add_argument(
        "--stability-concurrency",
        type=int,
        default=DEFAULT_STABILITY_CONCURRENCY,
        help=f"Concurrent clients for the stability workload. Default: {DEFAULT_STABILITY_CONCURRENCY}.",
    )
    parser.add_argument(
        "--stability-payload-bytes",
        type=int,
        default=DEFAULT_STABILITY_PAYLOAD_BYTES,
        help=f"Payload size per stability request. Default: {DEFAULT_STABILITY_PAYLOAD_BYTES}.",
    )
    parser.add_argument(
        "--transfer-concurrency",
        type=int,
        default=DEFAULT_TRANSFER_CONCURRENCY,
        help=f"Concurrent clients for symmetric transfer checks. Default: {DEFAULT_TRANSFER_CONCURRENCY}.",
    )
    parser.add_argument(
        "--transfer-bytes-per-connection",
        type=int,
        default=DEFAULT_TRANSFER_BYTES_PER_CONNECTION,
        help=(
            "Payload bytes transferred by each symmetric transfer connection. "
            f"Default: {DEFAULT_TRANSFER_BYTES_PER_CONNECTION}."
        ),
    )
    parser.add_argument(
        "--transfer-write-chunk-bytes",
        type=int,
        default=DEFAULT_TRANSFER_WRITE_CHUNK_BYTES,
        help=(
            "Logical write size used by transfer senders. "
            f"Default: {DEFAULT_TRANSFER_WRITE_CHUNK_BYTES}."
        ),
    )
    parser.add_argument(
        "--transfer-write-burst-chunks",
        type=int,
        default=DEFAULT_TRANSFER_WRITE_BURST_CHUNKS,
        help=(
            "Pause after this many writes during transfer workloads. "
            f"Default: {DEFAULT_TRANSFER_WRITE_BURST_CHUNKS} (disabled)."
        ),
    )
    parser.add_argument(
        "--transfer-write-burst-pause-micros",
        type=int,
        default=DEFAULT_TRANSFER_WRITE_BURST_PAUSE_MICROS,
        help=(
            "Pause duration in microseconds after each transfer burst. "
            f"Default: {DEFAULT_TRANSFER_WRITE_BURST_PAUSE_MICROS}."
        ),
    )
    parser.add_argument(
        "--skip-stability",
        action="store_true",
        help="Skip the short-connection stability workload and only run symmetric transfer benchmarks.",
    )
    parser.add_argument(
        "--tls-cert",
        help="PEM certificate (with optional chain) used to enable frpc TLS on the control port.",
    )
    parser.add_argument(
        "--tls-key",
        help="PEM private key matching --tls-cert.",
    )
    parser.add_argument(
        "--server-host",
        default="127.0.0.1",
        help="Host used by frpc to reach frps. Must match the certificate SAN when TLS is enabled.",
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
    transfer_pattern = TransferPattern(
        write_chunk_bytes=args.transfer_write_chunk_bytes,
        burst_chunks=args.transfer_write_burst_chunks,
        burst_pause_micros=args.transfer_write_burst_pause_micros,
    )

    output_dir = resolve_output_dir(args, repo_root)
    output_dir.mkdir(parents=True, exist_ok=True)

    paths = RuntimePaths(
        output_dir=output_dir,
        data_dir=output_dir / "data",
        db_path=(output_dir / "data" / "frps.sqlite"),
        frps_config_path=(output_dir / "data" / "config.json"),
        frps_log_path=output_dir / "frps.log",
        frpc_log_path=output_dir / "frpc.log",
        target_log_path=output_dir / "target.log",
        report_json_path=output_dir / "report.json",
        report_md_path=output_dir / "report.md",
    )

    stage = "prepare"
    ports: Ports | None = None
    token: TokenMaterial | None = None
    processes: list[ManagedProcess] = []
    target_handle: PerfTargetHandle | None = None
    sampler: ProcessSampler | None = None

    try:
        stage = "build or resolve binaries"
        print(f"[stage] {stage}")
        binaries = build_or_resolve_binaries(args, repo_root, output_dir)
        if args.target_mode == "go":
            binaries["perf-target"] = build_or_resolve_binary(
                args.perf_target_bin, repo_root / "frps", "perftarget", output_dir / executable_name("perf-target"),
            )

        stage = "allocate ports and token"
        print(f"[stage] {stage}")
        ports = allocate_ports()
        token = build_token_material()

        stage = "create sqlite file and frps config"
        print(f"[stage] {stage}")
        init_sqlite_db(paths.db_path)
        write_frps_config(paths.frps_config_path, paths.db_path, ports, args.frps_log_level)

        if args.tls_cert:
            # 入口证书在 frps 启动时解析，因此先用一次临时启动建好 schema，
            # 写入证书后再正式启动。
            if not args.tls_key:
                raise ValueError("--tls-key is required with --tls-cert")
            stage = "bootstrap schema for entry certificate"
            print(f"[stage] {stage}")
            bootstrap_schema(binaries["frps"], paths.output_dir, paths.db_path, ports.management, args.timeout)

            stage = "seed entry certificate"
            print(f"[stage] {stage}")
            seed_entry_certificate(
                paths.db_path,
                Path(args.tls_cert).resolve(),
                Path(args.tls_key).resolve(),
                "frpc_tls",
            )

        stage = "start frps"
        print(f"[stage] {stage}")
        frps_process = start_process(
            name="frps",
            command=[str(binaries["frps"])],
            cwd=paths.output_dir,
            log_path=paths.frps_log_path,
        )
        processes.append(frps_process)

        stage = "wait for frps management api"
        print(f"[stage] {stage}")
        wait_http_ready(
            url=f"http://127.0.0.1:{ports.management}/readyz",
            timeout_seconds=args.timeout,
            processes=processes,
        )

        stage = "wait for frps control listener and schema bootstrap"
        print(f"[stage] {stage}")
        wait_log_contains(paths.frps_log_path, "frpc control listener ready", args.timeout, processes)
        wait_sqlite_schema(paths.db_path, min(args.timeout, 15.0))

        stage = "seed runtime data"
        print(f"[stage] {stage}")
        seed_runtime_data(paths.db_path, token, ports)

        stage = "start perf target server"
        print(f"[stage] {stage}")
        if args.target_mode == "python":
            target_handle = run_perf_target_server("127.0.0.1", ports.target)
        else:
            target_process = start_process(
                name="perf-target",
                command=[str(binaries["perf-target"]), "--listen", f"127.0.0.1:{ports.target}"],
                cwd=repo_root / "frps",
                log_path=paths.target_log_path,
            )
            processes.append(target_process)
            wait_tcp_ready("127.0.0.1", ports.target, args.timeout, processes)

        stage = "start frpc"
        print(f"[stage] {stage}")
        frpc_process = start_process(
            name="frpc",
            command=[
                str(binaries["frpc"]),
                "--server",
                f"{args.server_host}:{ports.control}",
                "--key",
                token.frpc_token,
                *( ["--tls"] if args.tls_cert else [] ),
            ],
            cwd=repo_root / "frpc",
            log_path=paths.frpc_log_path,
            env={"FRPC_LOG_LEVEL": args.frpc_log_level},
        )
        processes.append(frpc_process)

        stage = "wait for remote tcp listener"
        print(f"[stage] {stage}")
        wait_log_contains(paths.frps_log_path, "frpc control login succeeded", args.timeout, processes)
        wait_log_contains(paths.frps_log_path, "config acknowledged", args.timeout, processes)
        wait_log_contains(paths.frps_log_path, "tcp tunnel listener ready", args.timeout, processes)
        wait_log_contains(paths.frpc_log_path, "登录成功", args.timeout, processes)
        wait_log_contains(paths.frpc_log_path, "领取配置", args.timeout, processes)

        sampler = ProcessSampler({process.name: process for process in processes}, PROCESS_SAMPLE_INTERVAL_SECONDS)
        sampler.start()

        stage = "run symmetric upload throughput benchmark"
        print(f"[stage] {stage}")
        upload = run_transfer_workload(
            workload_name="upload_symmetric",
            host="127.0.0.1",
            port=ports.remote,
            concurrency=args.transfer_concurrency,
            bytes_per_connection=args.transfer_bytes_per_connection,
            transfer_pattern=transfer_pattern,
            timeout_seconds=args.timeout,
            processes=processes,
        )

        stage = "run symmetric download throughput benchmark"
        print(f"[stage] {stage}")
        download = run_transfer_workload(
            workload_name="download_symmetric",
            host="127.0.0.1",
            port=ports.remote,
            concurrency=args.transfer_concurrency,
            bytes_per_connection=args.transfer_bytes_per_connection,
            transfer_pattern=transfer_pattern,
            timeout_seconds=args.timeout,
            processes=processes,
        )

        if args.skip_stability:
            stability = build_skipped_stability_workload(args)
        else:
            stage = "run stability benchmark"
            print(f"[stage] {stage}")
            stability = run_stability_workload(
                host="127.0.0.1",
                port=ports.remote,
                concurrency=args.stability_concurrency,
                duration_seconds=args.stability_duration,
                payload_bytes=args.stability_payload_bytes,
                timeout_seconds=args.timeout,
                processes=processes,
            )

        stage = "collect process summary"
        print(f"[stage] {stage}")
        process_summary = sampler.stop() if sampler is not None else {}
        process_samples = sampler.samples() if sampler is not None else {}
        sampler = None

        report = build_report(
            repo_root=repo_root,
            paths=paths,
            ports=ports,
            args=args,
            stability=stability,
            upload=upload,
            download=download,
            process_summary=process_summary,
            process_samples=process_samples,
        )

        stage = "write reports"
        print(f"[stage] {stage}")
        paths.report_json_path.write_text(json.dumps(report, indent=2), encoding="utf-8")
        paths.report_md_path.write_text(render_markdown_report(report), encoding="utf-8")

        print("[ok] performance benchmark completed")
        print(f"[info] output_dir={paths.output_dir}")
        print(f"[info] report_json={paths.report_json_path}")
        print(f"[info] report_md={paths.report_md_path}")
        if args.skip_stability:
            print("[info] stability_skipped=1")
        else:
            print(f"[info] stability_attempts={stability['attempts']} success={stability['success']} failures={stability['failures']}")
        print(
            "[info] upload_symmetric_mbps="
            f"{upload['throughput_mbps']:.2f} "
            f"download_symmetric_mbps={download['throughput_mbps']:.2f}"
        )
        return 0
    except Exception as exc:
        print(f"[FAIL] stage={stage}: {exc}", file=sys.stderr)
        if ports is not None:
            print(f"[FAIL] ports={asdict(ports)}", file=sys.stderr)
        if token is not None:
            print(f"[FAIL] token_id={token.token_id}", file=sys.stderr)
        print(f"[FAIL] output_dir={paths.output_dir}", file=sys.stderr)
        dump_process_logs(processes)
        return 1
    finally:
        if sampler is not None:
            try:
                sampler.stop()
            except Exception:
                pass
        if target_handle is not None:
            target_handle.server.shutdown()
            target_handle.server.server_close()
            target_handle.thread.join(timeout=5.0)
        cleanup(processes)


def validate_args(args: argparse.Namespace) -> None:
    if args.timeout <= 0:
        raise ValueError("--timeout must be positive")
    if args.stability_duration <= 0:
        raise ValueError("--stability-duration must be positive")
    if args.stability_concurrency <= 0:
        raise ValueError("--stability-concurrency must be positive")
    if args.stability_payload_bytes <= 0:
        raise ValueError("--stability-payload-bytes must be positive")
    if args.transfer_concurrency <= 0:
        raise ValueError("--transfer-concurrency must be positive")
    if args.transfer_bytes_per_connection <= 0:
        raise ValueError("--transfer-bytes-per-connection must be positive")
    if args.transfer_write_chunk_bytes <= 0:
        raise ValueError("--transfer-write-chunk-bytes must be positive")
    if args.transfer_write_burst_chunks < 0:
        raise ValueError("--transfer-write-burst-chunks must be non-negative")
    if args.transfer_write_burst_pause_micros < 0:
        raise ValueError("--transfer-write-burst-pause-micros must be non-negative")
    if args.transfer_write_burst_pause_micros > 0 and args.transfer_write_burst_chunks == 0:
        raise ValueError("--transfer-write-burst-chunks must be positive when burst pause is set")
    if args.target_mode != "go" and args.perf_target_bin:
        raise ValueError("--perf-target-bin only applies when --target-mode=go")


def resolve_output_dir(args: argparse.Namespace, repo_root: Path) -> Path:
    if args.output_dir:
        return Path(args.output_dir).resolve()
    timestamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S-%f")
    return (repo_root / "test" / "tmp" / f"perf-{timestamp}").resolve()


def has_windows_ephemeral_port_error(workload: dict[str, object]) -> bool:
    errors = workload.get("errors")
    if not isinstance(errors, dict):
        return False
    return any("WinError 10048" in str(key) for key in errors)


def has_only_windows_ephemeral_port_errors(workload: dict[str, object]) -> bool:
    errors = workload.get("errors")
    if not isinstance(errors, dict) or not errors:
        return False
    return all("WinError 10048" in str(key) for key in errors)


def build_report(
    repo_root: Path,
    paths: RuntimePaths,
    ports: Ports,
    args: argparse.Namespace,
    stability: dict[str, object],
    upload: dict[str, object],
    download: dict[str, object],
    process_summary: dict[str, dict[str, float | int | None]],
    process_samples: dict[str, list[dict[str, float | int]]],
) -> dict[str, object]:
    analysis = analyze_report(stability, upload, download)
    return {
        "generated_at": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "repo_root": str(repo_root),
        "output_dir": str(paths.output_dir),
        "ports": asdict(ports),
        "parameters": {
            "timeout_seconds": args.timeout,
            "target_mode": args.target_mode,
            "skip_stability": args.skip_stability,
            "stability_duration_seconds": args.stability_duration,
            "stability_concurrency": args.stability_concurrency,
            "stability_payload_bytes": args.stability_payload_bytes,
            "transfer_concurrency": args.transfer_concurrency,
            "transfer_bytes_per_connection": args.transfer_bytes_per_connection,
            "transfer_write_chunk_bytes": args.transfer_write_chunk_bytes,
            "transfer_write_burst_chunks": args.transfer_write_burst_chunks,
            "transfer_write_burst_pause_micros": args.transfer_write_burst_pause_micros,
            "frps_log_level": args.frps_log_level,
            "frpc_log_level": args.frpc_log_level,
        },
        "workloads": {
            "stability": stability,
            "upload": upload,
            "download": download,
        },
        "process_summary": process_summary,
        "process_samples": process_samples,
        "analysis": analysis,
    }


def analyze_report(
    stability: dict[str, object],
    upload: dict[str, object],
    download: dict[str, object],
) -> dict[str, object]:
    notes: list[str] = []
    verdict = "pass"
    notes.append(
        "Primary goal: detect proxy-chain or code-path failures under load. Throughput and latency are secondary signals."
    )

    stability_skipped = bool(stability.get("skipped"))
    stability_failures = int(stability["failures"])
    upload_failures = int(upload["failures"])
    download_failures = int(download["failures"])
    host_limited = (
        not stability_skipped
        and stability_failures > 0
        and upload_failures == 0
        and download_failures == 0
        and has_only_windows_ephemeral_port_errors(stability)
    )
    if stability_skipped:
        notes.append("Stability workload was skipped for this run; this report only validates transfer throughput paths.")
    if stability_failures or upload_failures or download_failures:
        if host_limited:
            verdict = "host_limited"
            notes.append(
                "Failures only appeared as local WinError 10048 during short-connection stability churn; treat this as test-host pressure first."
            )
            notes.append(
                "Symmetric transfer workloads still completed, so this run does not yet provide direct evidence of a frps/frpc proxy-chain failure."
            )
        else:
            verdict = "attention"
            notes.append(
                "One or more workloads reported failures; prioritize raw error counters and frps/frpc logs before reading throughput numbers."
            )
    else:
        notes.append("All benchmark workloads completed without transport-level failures.")

    latency = stability["latency_ms"]
    if not stability_skipped and isinstance(latency, dict):
        p50 = latency.get("p50")
        p95 = latency.get("p95")
        if isinstance(p50, (int, float)) and isinstance(p95, (int, float)) and p50 > 0:
            if p95 > p50 * 3:
                verdict = "attention"
                notes.append("Tail latency is noticeably wider than median latency under the stability workload.")
            else:
                notes.append("Tail latency stayed close to the median during the stability workload.")

    upload_mbps = float(upload["throughput_mbps"])
    download_mbps = float(download["throughput_mbps"])
    if upload_mbps > 0 and download_mbps > 0:
        ratio = max(upload_mbps, download_mbps) / min(upload_mbps, download_mbps)
        if ratio > 1.5:
            notes.append("Symmetric upload and download transfer rates are imbalanced; inspect directional buffering and copy paths.")
        else:
            notes.append("Symmetric upload and download transfer rates stayed in a similar range.")

    if has_windows_ephemeral_port_error(stability) or has_windows_ephemeral_port_error(upload) or has_windows_ephemeral_port_error(download):
        notes.append(
            "Detected WinError 10048 in local loopback clients; this usually indicates ephemeral port or TIME_WAIT pressure on the test host."
        )

    if upload_mbps < 100 or download_mbps < 100:
        notes.append("Single-host loopback transfer rate is below 100 Mbps on at least one direction; inspect frame-copy overhead.")
    else:
        notes.append("Loopback transfer rate is above 100 Mbps in both directions.")

    return {
        "verdict": verdict,
        "notes": notes,
    }


def render_markdown_report(report: dict[str, object]) -> str:
    workloads = report["workloads"]
    stability = workloads["stability"]
    upload = workloads["upload"]
    download = workloads["download"]
    process_summary = report["process_summary"]
    analysis = report["analysis"]

    lines = [
        "# FRP TCP Pressure Report",
        "",
        f"- Generated at: `{report['generated_at']}`",
        f"- Output dir: `{report['output_dir']}`",
        f"- Target mode: `{report['parameters']['target_mode']}`",
        (
            "- Transfer write pattern: "
            f"`chunk={report['parameters']['transfer_write_chunk_bytes']} "
            f"burst_chunks={report['parameters']['transfer_write_burst_chunks']} "
            f"burst_pause_us={report['parameters']['transfer_write_burst_pause_micros']}`"
        ),
        f"- Ports: `{json.dumps(report['ports'], ensure_ascii=True)}`",
        "",
        "## Workloads",
        "",
        (
            "- Stability: skipped"
            if stability.get("skipped")
            else (
                f"- Stability: concurrency `{stability['concurrency']}`, payload `{stability['payload_bytes']}` bytes, "
                f"duration `{stability['duration_seconds']:.2f}` s, success `{stability['success']}/{stability['attempts']}`"
            )
        ),
        (
            f"- Symmetric upload: concurrency `{upload['concurrency']}`, payload `{upload['bytes_per_connection']}` bytes per connection, "
            f"throughput `{upload['throughput_mbps']:.2f}` Mbps, success `{upload['success']}/{upload['connections']}`"
        ),
        (
            f"- Symmetric download: concurrency `{download['concurrency']}`, payload `{download['bytes_per_connection']}` bytes per connection, "
            f"throughput `{download['throughput_mbps']:.2f}` Mbps, success `{download['success']}/{download['connections']}`"
        ),
        "",
        "## Stability",
        "",
    ]

    if stability.get("skipped"):
        lines.append("- Skipped for this run.")
    else:
        lines.extend(
            [
                f"- Requests per second: `{stability['requests_per_second']:.2f}`",
                f"- Failures: `{stability['failures']}`",
                f"- Latency ms: `{json.dumps(stability['latency_ms'], ensure_ascii=True)}`",
                f"- Errors: `{json.dumps(stability['errors'], ensure_ascii=True)}`",
            ]
        )

    lines.extend(
        [
            "",
            "## Symmetric Transfer",
            "",
            (
                f"- Symmetric upload bytes/s: `{upload['throughput_bytes_per_second']:.2f}` "
                f"({upload['throughput_mbps']:.2f} Mbps)"
            ),
            f"- Symmetric upload per-connection seconds: `{json.dumps(upload['connection_seconds'], ensure_ascii=True)}`",
            f"- Symmetric upload errors: `{json.dumps(upload['errors'], ensure_ascii=True)}`",
            (
                f"- Symmetric download bytes/s: `{download['throughput_bytes_per_second']:.2f}` "
                f"({download['throughput_mbps']:.2f} Mbps)"
            ),
            f"- Symmetric download per-connection seconds: `{json.dumps(download['connection_seconds'], ensure_ascii=True)}`",
            f"- Symmetric download errors: `{json.dumps(download['errors'], ensure_ascii=True)}`",
            "",
            "## Process Summary",
            "",
        ]
    )

    for name, summary in process_summary.items():
        lines.append(f"- {name}: `{json.dumps(summary, ensure_ascii=True)}`")

    lines.extend(
        [
            "",
            "## Analysis",
            "",
            f"- Verdict: `{analysis['verdict']}`",
        ]
    )
    for note in analysis["notes"]:
        lines.append(f"- {note}")

    lines.append("")
    return "\n".join(lines)


if __name__ == "__main__":
    sys.exit(main())

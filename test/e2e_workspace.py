from __future__ import annotations

import argparse
import json
import os
import shutil
import subprocess
from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class RuntimePaths:
    output_dir: Path
    workspace_dir: Path
    data_dir: Path
    webui_dir: Path
    webui_dist_dir: Path
    frps_bin_path: Path
    frpc_bin_path: Path
    config_path: Path
    db_path: Path
    frps_log_path: Path
    frpc_log_path: Path
    result_json_path: Path


def build_runtime_paths(output_dir: Path) -> RuntimePaths:
    workspace_dir = output_dir / "workspace"
    data_dir = workspace_dir / "data"
    webui_dir = workspace_dir / "webui"
    return RuntimePaths(
        output_dir=output_dir,
        workspace_dir=workspace_dir,
        data_dir=data_dir,
        webui_dir=webui_dir,
        webui_dist_dir=webui_dir / "dist",
        frps_bin_path=workspace_dir / executable_name("frps"),
        frpc_bin_path=output_dir / executable_name("frpc"),
        config_path=data_dir / "config.json",
        db_path=data_dir / "frps.db",
        frps_log_path=output_dir / "frps.log",
        frpc_log_path=output_dir / "frpc.log",
        result_json_path=output_dir / "result.json",
    )


def executable_name(base: str) -> str:
    return f"{base}.exe" if os.name == "nt" else base


def prepare_output_dirs(output_dir: Path) -> None:
    if output_dir.exists() and any(output_dir.iterdir()):
        raise RuntimeError(f"choose an empty --output-dir to preserve existing files in {output_dir}")
    workspace = output_dir / "workspace"
    (workspace / "data").mkdir(parents=True)
    (workspace / "webui").mkdir()


def build_go_binary(module_dir: Path, package: str, output_path: Path) -> None:
    if shutil.which("go") is None:
        raise RuntimeError(f"go executable not found in PATH, cannot build {package}")
    result = subprocess.run(
        ["go", "build", "-o", str(output_path), package],
        cwd=str(module_dir),
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        check=False,
    )
    if result.returncode != 0:
        raise RuntimeError(
            f"go build failed for {package} in {module_dir}\nstdout:\n{result.stdout}\nstderr:\n{result.stderr}"
        )


def build_or_resolve_binary(
    source: str | None, module_dir: Path, command: str, output_path: Path,
) -> Path:
    if source:
        path = Path(source).resolve()
        if not path.is_file():
            raise RuntimeError(f"{command} binary does not exist: {path}")
        return path
    build_go_binary(module_dir, f"./cmd/{command}", output_path)
    return output_path


def build_or_resolve_binaries(args: argparse.Namespace, repo_root: Path, output_dir: Path) -> dict[str, Path]:
    return {
        name: build_or_resolve_binary(source, repo_root / name, name, output_dir / executable_name(name))
        for name, source in (("frps", args.frps_bin), ("frpc", args.frpc_bin))
    }


def build_or_copy_binary(source: str | None, module_dir: Path, command: str, output_path: Path) -> None:
    binary = build_or_resolve_binary(source, module_dir, command, output_path)
    if binary != output_path:
        shutil.copy2(binary, output_path)


def resolve_webui_dist(args: argparse.Namespace, repo_root: Path) -> Path:
    if args.webui_dist:
        source = Path(args.webui_dist).resolve()
        if not source.is_dir():
            raise RuntimeError(f"webui dist directory does not exist: {source}")
        index_path = source / "index.html"
        if not index_path.is_file():
            raise RuntimeError(f"webui dist directory is missing index.html: {index_path}")
        return source

    dist_dir = (repo_root / "frps" / "webui" / "dist").resolve()
    if dist_dir.is_dir() and (dist_dir / "index.html").is_file():
        return dist_dir

    npm_executable = resolve_npm_executable()
    if npm_executable is None:
        raise RuntimeError("npm executable not found in PATH; pass --webui-dist to skip building")

    result = subprocess.run(
        [npm_executable, "run", "build"],
        cwd=str(repo_root / "frps" / "webui"),
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
        check=False,
    )
    if result.returncode != 0:
        raise RuntimeError(
            "npm run build failed for frps/webui\n"
            f"stdout:\n{result.stdout}\n"
            f"stderr:\n{result.stderr}"
        )

    if not dist_dir.is_dir() or not (dist_dir / "index.html").is_file():
        raise RuntimeError(f"webui dist directory was not produced: {dist_dir}")
    return dist_dir


def resolve_npm_executable() -> str | None:
    candidates = ("npm.cmd", "npm") if os.name == "nt" else ("npm",)
    for candidate in candidates:
        resolved = shutil.which(candidate)
        if resolved:
            return resolved
    return None


def write_config_file(
    config_path: Path, control_port: int, management_port: int, log_level: str, webui_prefix: str = "",
) -> None:
    config = {
        "control_listen_addr": f"127.0.0.1:{control_port}",
        "management_listen_addr": f"127.0.0.1:{management_port}",
        "database": {"type": "sqlite", "path": "./frps.db"},
        "webui": {"dist_dir": "../webui/dist", "path_prefix": webui_prefix},
        "log": {"level": log_level, "format": "text"},
    }
    config_path.write_text(json.dumps(config, indent=2), encoding="utf-8")

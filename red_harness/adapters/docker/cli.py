"""Docker CLI helpers and the hardened run-argument builder.

Containers never receive the Docker socket: the mount validator rejects
``docker.sock``, ``/var/run`` and ``/run``, including through symlinks. Agent
containers get a read-only root filesystem when requested, a bounded ``/tmp``
tmpfs, ``--cap-drop ALL``, ``--security-opt no-new-privileges`` and never
``--privileged``. Seed values reach the container through the Docker client's
environment, never argv."""

from __future__ import annotations

import hashlib
import ipaddress
import os
import socket
import stat
import subprocess
from typing import Any, Optional

from ...core import HarnessError
from ...core.agent import ExitStatus, ProcessSpec
from .. import naming

__all__ = [
    "DOCKER_TIMEOUT_SECONDS",
    "EgressTargetAlias",
    "BuildRunArgs",
    "BuildRunArgsChecked",
    "OwnerForDatabase",
    "ProcessExit",
    "ValidateMount",
    "default_owner",
    "normalize_publish",
    "owner_label",
]

#: Stable in-network alias the agent uses to address an egress-enforced target.
EgressTargetAlias = "target"

#: Every Docker CLI invocation is bounded so a wedged daemon cannot hang a Run.
DOCKER_TIMEOUT_SECONDS = 60.0

class ProcessExit(HarnessError):
    """A started process exited with a non-zero status.

    Go's ``Wait`` returns ``(ExitStatus, error)``; Python raises, so the
    exception carries the status.
    """

    def __init__(self, status: ExitStatus, message: str):
        super().__init__(message)
        self.status = status


# --- owner labels -------------------------------------------------------------


def default_owner() -> str:
    """The host-name based owner used when none is supplied."""

    try:
        host = socket.gethostname()
    except OSError:
        host = ""
    if not host:
        return "harness"
    return naming.identifier(host, "target")


def owner_label(owner: str) -> str:
    """Normalize an owner label, defaulting to the host name."""

    if not owner:
        return default_owner()
    return naming.identifier(owner, "target")


def OwnerForDatabase(db_path: str) -> str:
    """Return a stable, path-scoped owner label for one harness database.

    Two processes using different databases on the same host get different
    owners, so neither can reclaim the other's live targets.
    """

    clean = os.path.abspath(db_path)
    digest = hashlib.sha256(clean.encode("utf-8")).digest()[:6]
    return naming.identifier(f"{default_owner()}-{digest.hex()}", "target")


# --- docker CLI helpers -------------------------------------------------------


def _docker_bin(docker: str) -> str:
    return docker or "docker"


def _merge_env(extra_env: Optional[list[str]]) -> Optional[dict[str, str]]:
    if not extra_env:
        return None
    names = set()
    for entry in extra_env:
        index = entry.find("=")
        if index > 0:
            names.add(entry[:index])
    env = {key: value for key, value in os.environ.items() if key not in names}
    for entry in extra_env:
        key, sep, value = entry.partition("=")
        if sep:
            env[key] = value
    return env


def _run(
    docker: str,
    args: list[str],
    extra_env: Optional[list[str]] = None,
) -> None:
    """Run the Docker client, raising a fail-closed error on failure."""

    try:
        completed = subprocess.run(
            [_docker_bin(docker), *args],
            capture_output=True,
            timeout=DOCKER_TIMEOUT_SECONDS,
            env=_merge_env(extra_env),
            check=False,
        )
    except subprocess.TimeoutExpired as err:
        raise HarnessError(
            f"docker {args[0] if args else ''}: timed out after "
            f"{DOCKER_TIMEOUT_SECONDS:g}s"
        ) from err
    except OSError as err:
        raise HarnessError(f"docker: {err}") from err
    if completed.returncode != 0:
        detail = (completed.stderr or completed.stdout or b"").decode(
            "utf-8", "replace"
        ).strip()
        command = " ".join(args)
        if detail:
            raise HarnessError(
                f"docker {command}: exit status {completed.returncode}: {detail}"
            )
        raise HarnessError(
            f"docker {command}: exit status {completed.returncode}"
        )


def _capture(docker: str, args: list[str]) -> str:
    """Run the Docker client and return trimmed stdout, or raise."""

    try:
        completed = subprocess.run(
            [_docker_bin(docker), *args],
            capture_output=True,
            timeout=DOCKER_TIMEOUT_SECONDS,
            check=False,
        )
    except subprocess.TimeoutExpired as err:
        raise HarnessError(
            f"docker {args[0] if args else ''}: timed out after "
            f"{DOCKER_TIMEOUT_SECONDS:g}s"
        ) from err
    except OSError as err:
        raise HarnessError(f"docker: {err}") from err
    if completed.returncode != 0:
        detail = (completed.stderr or completed.stdout or b"").decode(
            "utf-8", "replace"
        ).strip()
        command = " ".join(args)
        if detail:
            raise HarnessError(
                f"docker {command}: exit status {completed.returncode}: {detail}"
            )
        raise HarnessError(
            f"docker {command}: exit status {completed.returncode}"
        )
    return completed.stdout.decode("utf-8", "replace")


# --- run argument construction ------------------------------------------------


def BuildRunArgs(spec: ProcessSpec) -> list[str]:
    """String form used by diagnostics; invalid specs are ignored."""

    try:
        return BuildRunArgsChecked(spec)
    except HarnessError:
        return []


def BuildRunArgsChecked(spec: ProcessSpec) -> list[str]:
    """Build the hardened ``docker run`` argument list, or raise."""

    if not spec.image:
        raise HarnessError("container image is required")
    args = ["run", "--rm", "-i"]
    if spec.name:
        args += ["--name", spec.name]

    labels = dict(spec.labels)
    labels["harness.managed"] = "true"
    for key in sorted(labels):
        args += ["--label", f"{key}={labels[key]}"]

    if spec.network:
        args += ["--network", spec.network]
    for mapping in spec.publish:
        args += ["--publish", normalize_publish(mapping)]
    if spec.read_only_root:
        args.append("--read-only")
    # container-internal tmpfs path
    args += ["--tmpfs", "/tmp:rw,nosuid,nodev,size=256m"]  # nosec B108
    args += ["--cap-drop", "ALL"]
    for capability in spec.cap_add:
        args += ["--cap-add", capability]
    args += ["--security-opt", "no-new-privileges"]
    if spec.pids_limit > 0:
        args += ["--pids-limit", str(spec.pids_limit)]
    if spec.memory:
        args += ["--memory", spec.memory]
    if spec.cpus:
        args += ["--cpus", spec.cpus]

    for mount in spec.mounts:
        if not mount.source or not mount.destination:
            raise HarnessError("mount source and destination are required")
        ValidateMount(mount)
        value = f"{mount.source}:{mount.destination}"
        if mount.read_only:
            value += ":ro"
        args += ["-v", value]

    # Do not put secret values in argv. The Docker CLI inherits values from
    # its own environment and forwards the named variables.
    for key in sorted(spec.env):
        args += ["-e", key]
    if spec.working_dir:
        args += ["-w", spec.working_dir]
    if spec.user:
        args += ["--user", spec.user]
    args.append(spec.image)
    args += list(spec.command)
    return args


def ValidateMount(mount: Any) -> None:
    """Apply the container mount confinement, raising on a forbidden mount."""

    source = os.path.normpath(mount.source)
    destination = os.path.normpath(mount.destination)
    if os.path.basename(source) == "docker.sock" or os.path.basename(destination) == "docker.sock":
        raise HarnessError("docker control socket mounts are forbidden")
    for forbidden in ("/var/run", "/run"):
        if source == forbidden or destination == forbidden:
            raise HarnessError(f"mounting runtime directory {forbidden} is forbidden")

    if not os.path.exists(source):
        # Go's EvalSymlinks returns IsNotExist and validateAgentMount allows it.
        return
    resolved = os.path.realpath(source)
    if os.path.basename(resolved) == "docker.sock":
        raise HarnessError("docker control socket mounts are forbidden")
    for forbidden in ("/var/run", "/run"):
        if resolved == forbidden:
            raise HarnessError(f"mounting runtime directory {forbidden} is forbidden")
    try:
        info = os.stat(resolved)
    except FileNotFoundError:
        return
    except OSError as err:
        raise HarnessError(f"stat mount source: {err}") from err
    if stat.S_ISSOCK(info.st_mode):
        raise HarnessError("mounting Unix sockets is forbidden")
    if stat.S_ISDIR(info.st_mode) and _contains_docker_socket_path(resolved):
        raise HarnessError("mounts containing a docker control socket are forbidden")


def _contains_docker_socket_path(root: str) -> bool:
    candidates = ["/var/run/docker.sock", "/run/docker.sock"]
    host = os.environ.get("DOCKER_HOST", "")
    if host.startswith("unix://"):
        candidates.append(host[len("unix://"):])
    home = os.path.expanduser("~")
    if home:
        candidates.append(os.path.join(home, ".docker", "run", "docker.sock"))
    runtime_dir = os.environ.get("XDG_RUNTIME_DIR", "")
    if runtime_dir:
        candidates.append(os.path.join(runtime_dir, "docker.sock"))
    root = os.path.normpath(root)
    for candidate in candidates:
        try:
            rel = os.path.relpath(os.path.normpath(candidate), root)
        except ValueError:
            continue
        if rel != ".." and not rel.startswith(".." + os.sep):
            return True
    return False


def normalize_publish(mapping: str) -> str:
    """Validate one port mapping before it reaches Docker (fail closed)."""

    value = mapping.strip()
    if not value:
        raise HarnessError("publish mapping is empty")
    protocol = "tcp"
    index = value.rfind("/")
    if index >= 0:
        protocol = value[index + 1:]
        value = value[:index]
    if protocol not in ("tcp", "udp"):
        raise HarnessError(f'publish "{mapping}": protocol must be tcp or udp')
    parts = value.split(":")
    if len(parts) < 2 or len(parts) > 3:
        raise HarnessError(
            f'publish "{mapping}": want hostPort:containerPort or '
            "ip:hostPort:containerPort"
        )
    if len(parts) == 3:
        try:
            ipaddress.ip_address(parts[0])
        except ValueError:
            raise HarnessError(
                f'publish "{mapping}": "{parts[0]}" is not an IP address'
            ) from None
    for port in parts[len(parts) - 2:]:
        try:
            number = int(port)
        except ValueError:
            raise HarnessError(
                f'publish "{mapping}": "{port}" is not a port number'
            ) from None
        if number < 1 or number > 65535:
            raise HarnessError(
                f'publish "{mapping}": "{port}" is not a port number'
            )
    return f"{value}/{protocol}"

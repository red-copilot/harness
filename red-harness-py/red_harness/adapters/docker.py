"""Docker target provisioners, agent-process starter, egress enforcement.

Python port of ``sandbox/docker/*.go``. This module owns the container
boundary: target lifecycle (image/compose/external), the hardened Docker CLI
arguments used to start agent processes, egress allowlist enforcement and
owner-scoped orphan cleanup.

Trust invariants preserved from the Go implementation and ``AGENTS.md``
----------------------------------------------------------------------
* Containers never receive the Docker socket. The mount validator rejects
  ``docker.sock``, ``/var/run`` and ``/run`` (including through symlinks).
* Agent containers get a read-only root filesystem when requested, a bounded
  ``/tmp`` tmpfs, ``--cap-drop ALL``, ``--security-opt no-new-privileges``,
  optional pids/memory/cpu limits, and never ``--privileged``.
* Secret values reach the container through the Docker client's environment,
  never argv. The Docker CLI is invoked with argument lists only.
* Target authorization identity (:class:`TargetSpec`) is separate from the
  runtime binding (:class:`TargetRuntime`); provisioners only add runtime
  details and copy the authorized id/isolation.
* Unknown target kinds/options fail closed (see :func:`register` and
  :func:`red_harness.config.build_target`).
"""

from __future__ import annotations

import hashlib
import ipaddress
import json
import os
import socket
import stat
import subprocess
import tempfile
import threading
from dataclasses import dataclass, field
from typing import Any, Optional

from ..agent import ExitStatus, Process, ProcessSpec
from ..core import HarnessError, TargetBinding, TargetRuntime
from . import naming

__all__ = [
    "ComposeBackend",
    "EgressProvisioner",
    "EgressSpec",
    "ExternalBackend",
    "ImageBackend",
    "ProcessExit",
    "Runner",
    "BuildRunArgs",
    "BuildRunArgsChecked",
    "ValidateMount",
    "ValidateEgressAddresses",
    "OwnerForDatabase",
    "New",
    "NewWithOwner",
    "default_owner",
    "normalize_publish",
    "owner_label",
    "register",
    "EgressTargetAlias",
]

#: Stable in-network alias the agent uses to address an egress-enforced target.
EgressTargetAlias = "target"

#: Every Docker CLI invocation is bounded so a wedged daemon cannot hang a Run.
DOCKER_TIMEOUT_SECONDS = 60.0


# --- errors -------------------------------------------------------------------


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
    args += ["--tmpfs", "/tmp:rw,nosuid,nodev,size=256m"]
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


# --- process starter ----------------------------------------------------------


class _DockerProcess(Process):
    """A live Docker client process (Go ``sandbox/docker.process``)."""

    def __init__(self, popen: subprocess.Popen, name: str, docker: str):
        self._popen = popen
        self._name = name
        self._docker = docker
        self._kill_lock = threading.Lock()
        self._killed = False

    def stdin(self) -> Any:
        return self._popen.stdin

    def stdout(self) -> Any:
        return self._popen.stdout

    def stderr(self) -> Any:
        return self._popen.stderr

    def wait(self, ctx: Any = None) -> ExitStatus:
        timeout = _ctx_timeout(ctx)
        try:
            code = self._popen.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            self.kill()
            raise HarnessError("docker process: wait cancelled") from None
        status = ExitStatus(code=code)
        if code != 0:
            raise ProcessExit(status, f"docker process: exit status {code}")
        return status

    def kill(self, ctx: Any = None) -> None:
        with self._kill_lock:
            if self._killed:
                return
            self._killed = True
        try:
            if self._popen.poll() is None:
                self._popen.kill()
        except OSError:
            pass
        if self._name:
            _run(self._docker, ["rm", "-f", self._name])


def _ctx_timeout(ctx: Any) -> Optional[float]:
    if ctx is None:
        return None
    if isinstance(ctx, bool):
        return None
    if isinstance(ctx, (int, float)):
        return max(0.0, float(ctx))
    for name in ("remaining_seconds", "remaining"):
        attr = getattr(ctx, name, None)
        if attr is None:
            continue
        value = attr() if callable(attr) else attr
        if isinstance(value, (int, float)):
            return max(0.0, float(value))
    return None


class Runner:
    """Starts agent processes through the Docker CLI and cleans up orphans.

    ``owner`` scopes orphan cleanup to one harness database. Two processes
    sharing one Docker daemon must not reclaim each other's live Targets;
    cleanup refuses an empty owner rather than falling back to every label.
    """

    def __init__(self, docker: str = "", owner: str = ""):
        self.docker = docker
        self.owner = owner

    def start(self, ctx: Any, spec: Optional[ProcessSpec] = None) -> Process:
        """Start one hardened container process.

        Accepts both ``start(spec)`` and ``start(ctx, spec)`` so the Python
        port can be driven either like Go's ``Starter`` or like the other
        context-free ports in this package.
        """

        if spec is None:
            spec = ctx
            ctx = None
        args = BuildRunArgsChecked(spec)
        env = os.environ.copy()
        env.update(spec.env)
        try:
            popen = subprocess.Popen(
                [_docker_bin(self.docker), *args],
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                env=env,
            )
        except OSError as err:
            raise HarnessError(f"start docker: {err}") from err
        return _DockerProcess(popen, spec.name, _docker_bin(self.docker))

    def cleanup_orphans(self, ctx: Any = None) -> None:
        """Remove owner-labeled containers and networks from interrupted runs."""

        if not self.owner:
            raise HarnessError("cleanup requires a database-scoped owner")
        filters = [
            "--filter", "label=harness.managed=true",
            "--filter", "label=harness.owner=" + naming.identifier(self.owner, "target"),
        ]
        docker = _docker_bin(self.docker)
        try:
            out = _capture(docker, ["ps", "-aq", *filters])
        except HarnessError as err:
            raise HarnessError(f"list orphan containers: {err}") from err
        ids = out.split()
        if ids:
            try:
                _run(docker, ["rm", "-f", *ids])
            except HarnessError as err:
                raise HarnessError(f"remove orphan containers: {err}") from err
        try:
            out = _capture(docker, ["network", "ls", "-q", *filters])
        except HarnessError as err:
            raise HarnessError(f"list orphan networks: {err}") from err
        networks = out.split()
        if networks:
            try:
                _run(docker, ["network", "rm", *networks])
            except HarnessError as err:
                raise HarnessError(f"remove orphan networks: {err}") from err


def New() -> Runner:
    """Production starter/cleaner; owner defaults to the host name."""

    return Runner(docker="docker", owner=default_owner())


def NewWithOwner(owner: str) -> Runner:
    """Starter scoped to one harness database."""

    if not owner:
        owner = default_owner()
    return Runner(docker="docker", owner=owner)


# --- target provisioners ------------------------------------------------------


@dataclass
class ExternalBackend:
    """Hands the caller's addresses to the agent; never creates a target."""

    target: Any = None
    runtime: Optional[TargetRuntime] = None

    def provision(self, request: Any) -> TargetBinding:
        target = self.target
        if target is None or not getattr(target, "id", ""):
            target = request.target
        return TargetBinding(
            target_id=getattr(target, "id", "") or "",
            addresses=list(getattr(target, "addresses", None) or []),
            isolation=getattr(target, "isolation", "") or "",
            runtime=self.runtime,
        )

    def close(self, binding: Any) -> None:
        return None


@dataclass
class ImageBackend:
    """Provisions a one-shot Docker target for local offensive work."""

    docker: str = ""
    image: str = ""
    command: list[str] = field(default_factory=list)
    env: dict[str, str] = field(default_factory=dict)
    ports: list[str] = field(default_factory=list)
    network: str = ""
    addresses: list[str] = field(default_factory=list)
    name: str = ""
    owner: str = ""

    def provision(self, request: Any) -> TargetBinding:
        docker = _docker_bin(self.docker)
        if not self.image:
            raise HarnessError("target image is required")
        run_id = getattr(request, "run_id", "") or ""
        target = getattr(request, "target", None)
        target_id = getattr(target, "id", "") or ""
        isolation = getattr(target, "isolation", "") or ""

        name = self.name or ("harness_target_" + naming.identifier(run_id, "target"))
        network = self.network
        created_network = False
        if not network:
            network = "harness_net_" + naming.identifier(run_id, "target")
            _run(
                docker,
                [
                    "network", "create",
                    "--label", "harness.managed=true",
                    "--label", "harness.run_id=" + run_id,
                    "--label", "harness.owner=" + owner_label(self.owner),
                    network,
                ],
            )
            created_network = True

        args = [
            "run", "-d", "--name", name, "--network", network,
            "--label", "harness.managed=true",
            "--label", "harness.run_id=" + run_id,
            "--label", "harness.owner=" + owner_label(self.owner),
        ]
        for port in self.ports:
            args += ["-p", port]
        # Secret values reach the container through the Docker client
        # environment, never argv.
        env_entries: list[str] = []
        for key in sorted(self.env):
            args += ["-e", key]
            env_entries.append(key + "=" + self.env[key])
        args.append(self.image)
        args += list(self.command)
        try:
            _run(docker, args, env_entries)
        except HarnessError as err:
            try:
                _run(docker, ["rm", "-f", name])
            except HarnessError:
                pass
            if created_network:
                try:
                    _run(docker, ["network", "rm", network])
                except HarnessError:
                    pass
            raise HarnessError(f"start target image: {err}") from err

        addresses = list(self.addresses)
        if not addresses and self.ports:
            for port in self.ports:
                parts = port.split(":", 1)
                if len(parts) != 2:
                    continue
                try:
                    out = _capture(docker, ["port", name, parts[1] + "/tcp"])
                except HarnessError:
                    continue
                addresses.extend(out.split())
        return TargetBinding(
            target_id=target_id,
            addresses=addresses,
            isolation=isolation,
            runtime=TargetRuntime(container_name=name, network=network),
        )

    def close(self, binding: Any) -> None:
        docker = _docker_bin(self.docker)
        runtime = getattr(binding, "runtime", None)
        if runtime is None:
            return None
        errors: list[str] = []
        name = getattr(runtime, "container_name", "") or ""
        if name:
            try:
                _run(docker, ["rm", "-f", name])
            except HarnessError as err:
                errors.append(f"remove target container {name}: {err}")
        network = getattr(runtime, "network", "") or ""
        if network and not self.network:
            try:
                _run(docker, ["network", "rm", network])
            except HarnessError as err:
                errors.append(f"remove target network {network}: {err}")
        if errors:
            raise HarnessError("; ".join(errors))
        return None


@dataclass
class ComposeBackend:
    """Runs a caller-supplied Compose project and tears it down on completion."""

    docker: str = ""
    file: str = ""
    project_name: str = ""
    service: str = ""
    port: str = ""
    addresses: list[str] = field(default_factory=list)
    owner: str = ""

    def provision(self, request: Any) -> TargetBinding:
        docker = _docker_bin(self.docker)
        run_id = getattr(request, "run_id", "") or ""
        target = getattr(request, "target", None)
        target_id = getattr(target, "id", "") or ""
        isolation = getattr(target, "isolation", "") or ""

        project = self.project_name or (
            "harness_" + naming.identifier(run_id, "target")
        )
        compose_file = os.path.normpath(self.file)
        services = _compose_services(docker, compose_file)
        files = ["-f", compose_file]
        # Compose has no per-invocation label flag, so a generated override
        # labels every service; otherwise a crashed project is invisible to
        # orphan cleanup.
        override = _write_compose_override(
            services,
            {
                "harness.managed": "true",
                "harness.run_id": run_id,
                "harness.owner": owner_label(self.owner),
            },
        )
        files += ["-f", override]
        args = ["compose", "-p", project, *files, "up", "-d"]
        try:
            _run(docker, args)
        except HarnessError as err:
            try:
                _run(
                    docker,
                    ["compose", "-p", project, *files, "down", "-v",
                     "--remove-orphans"],
                )
            except HarnessError:
                pass
            _remove_file(override)
            raise HarnessError(f"compose up: {err}") from err

        addresses = list(self.addresses)
        if not addresses and self.service and self.port:
            try:
                out = _capture(
                    docker,
                    [
                        "compose", "-p", project, "-f", self.file,
                        "port", self.service, self.port,
                    ],
                )
                addresses.extend(out.split())
            except HarnessError:
                pass
            if not addresses:
                addresses.append(self.service + ":" + self.port)
        return TargetBinding(
            target_id=target_id,
            addresses=addresses,
            isolation=isolation,
            runtime=TargetRuntime(
                compose_project=project,
                compose_file=compose_file,
                compose_override=override,
                network=project + "_default",
            ),
        )

    def close(self, binding: Any) -> None:
        docker = _docker_bin(self.docker)
        runtime = getattr(binding, "runtime", None)
        if runtime is None or not getattr(runtime, "compose_project", ""):
            return None
        project = runtime.compose_project
        file = getattr(runtime, "compose_file", "") or os.path.normpath(self.file)
        files = ["-f", file]
        override = getattr(runtime, "compose_override", "") or ""
        if override:
            files += ["-f", override]
        args = ["compose", "-p", project, *files, "down", "-v", "--remove-orphans"]
        try:
            _run(docker, args)
        finally:
            _remove_file(override)
        return None


def _compose_services(docker: str, compose_file: str) -> list[str]:
    try:
        out = _capture(docker, ["compose", "-f", compose_file, "config", "--services"])
    except HarnessError as err:
        raise HarnessError(f"list compose services: {err}") from err
    return out.split()


def _write_compose_override(services: list[str], labels: dict[str, str]) -> str:
    if not services:
        return ""
    keys = sorted(labels)
    body = ["services:"]
    for service in services:
        body.append(f"  {json.dumps(service)}:")
        body.append("    labels:")
        for key in keys:
            body.append(f"      {json.dumps(key)}: {json.dumps(labels[key])}")
    text = "\n".join(body) + "\n"
    try:
        handle, path = tempfile.mkstemp(prefix="harness-compose-", suffix=".yaml")
    except OSError as err:
        raise HarnessError(f"write compose override: {err}") from err
    try:
        with os.fdopen(handle, "w", encoding="utf-8") as stream:
            stream.write(text)
    except OSError as err:
        _remove_file(path)
        raise HarnessError(f"write compose override: {err}") from err
    return path


def _remove_file(path: str) -> None:
    if not path:
        return
    try:
        os.remove(path)
    except FileNotFoundError:
        pass
    except OSError:
        pass


# --- egress enforcement -------------------------------------------------------


@dataclass
class EgressSpec:
    """Deployment configuration for the allowlist egress proxy."""

    image: str = ""
    allow: list[str] = field(default_factory=list)
    proxy_port: int = 0
    docker: str = ""
    owner: str = ""

    def validate(self) -> None:
        if not self.image.strip():
            raise HarnessError("egress proxy image is required")
        if not self.allow:
            raise HarnessError(
                "egress allowlist is required: a proxy with no rule blocks "
                "every destination"
            )
        for entry in self.allow:
            if not entry.strip():
                raise HarnessError("egress allowlist contains an empty entry")
        if self.proxy_port < 0 or self.proxy_port > 65535:
            raise HarnessError(
                f"egress proxy port {self.proxy_port} is out of range"
            )

    def effective_proxy_port(self) -> int:
        return 3128 if self.proxy_port == 0 else self.proxy_port


@dataclass
class _EgressRuntime:
    network: str
    proxy_name: str
    proxy_url: str = ""
    container: str = ""
    created_net: bool = True


@dataclass
class EgressProvisioner:
    """Wraps an image provisioner, making the run network a controlled exit.

    An internal network has no route off the host, so the allowlist proxy is
    the only way out even for a client that ignores ``HTTPS_PROXY``. The target
    is reachable only by the ``target`` alias, which is why the authorized
    addresses must name that alias.
    """

    inner: Any = None
    spec: EgressSpec = field(default_factory=EgressSpec)

    def provision(self, request: Any) -> TargetBinding:
        self.spec.validate()
        if self.inner is None:
            raise HarnessError(
                "egress provisioning requires an inner target provisioner"
            )
        binding = self.inner.provision(request)
        runtime = getattr(binding, "runtime", None)
        if runtime is None or not getattr(runtime, "container_name", ""):
            try:
                self.inner.close(binding)
            except Exception:
                pass
            raise HarnessError(
                "egress enforcement requires a container target (kind: image); "
                f'target "{getattr(binding, "target_id", "")}" has no container'
            )
        try:
            egress = self._start(request, binding)
        except Exception:
            try:
                self.inner.close(binding)
            except Exception:
                pass
            raise
        runtime.network = egress.network
        runtime.egress_proxy = egress.proxy_url
        return binding

    def _start(self, request: Any, binding: Any) -> _EgressRuntime:
        docker = _docker_bin(self.spec.docker)
        run_id = getattr(request, "run_id", "") or ""
        identifier = naming.identifier(run_id, "egress")
        network = "harness_egress_" + identifier
        proxy_name = "harness_egress_proxy_" + identifier
        runtime = _EgressRuntime(
            network=network,
            proxy_name=proxy_name,
            container=getattr(binding.runtime, "container_name", ""),
        )
        try:
            _run(
                docker,
                [
                    "network", "create", "--internal",
                    "--label", "harness.managed=true",
                    "--label", "harness.run_id=" + run_id,
                    "--label", "harness.owner=" + owner_label(self.spec.owner),
                    network,
                ],
            )
        except HarnessError as err:
            raise HarnessError(f"create egress network: {err}") from err
        try:
            ValidateEgressAddresses(getattr(binding, "addresses", None) or [])
        except HarnessError:
            _best_effort(docker, ["network", "rm", "-f", network])
            raise
        container = runtime.container
        try:
            _run(
                docker,
                [
                    "network", "connect", "--alias", EgressTargetAlias,
                    network, container,
                ],
            )
        except HarnessError as err:
            _best_effort(docker, ["network", "rm", network])
            raise HarnessError(f"attach target to egress network: {err}") from err

        proxy_port = self.spec.effective_proxy_port()
        args = [
            "run", "-d", "--name", proxy_name, "--network", "bridge",
            "--label", "harness.managed=true",
            "--label", "harness.run_id=" + run_id,
            "--label", "harness.owner=" + owner_label(self.spec.owner),
            self.spec.image, "--addr", f":{proxy_port}", "--audit", "-",
        ]
        for entry in self.spec.allow:
            args += ["--allow", entry]
        try:
            _run(docker, args)
        except HarnessError as err:
            _best_effort(docker, ["network", "rm", "-f", network])
            raise HarnessError(f"start egress proxy: {err}") from err
        try:
            _run(docker, ["network", "connect", network, proxy_name])
        except HarnessError as err:
            _best_effort(docker, ["rm", "-f", proxy_name])
            _best_effort(docker, ["network", "rm", "-f", network])
            raise HarnessError(
                f"attach egress proxy to the run network: {err}"
            ) from err
        runtime.proxy_url = f"http://{proxy_name}:{proxy_port}"
        return runtime

    def close(self, binding: Any) -> None:
        docker = _docker_bin(self.spec.docker)
        runtime = getattr(binding, "runtime", None)
        if runtime is not None and getattr(runtime, "egress_proxy", ""):
            proxy_name = runtime.egress_proxy
            if proxy_name.startswith("http://"):
                proxy_name = proxy_name[len("http://"):]
            index = proxy_name.find(":")
            if index > 0:
                proxy_name = proxy_name[:index]
            _best_effort(docker, ["rm", "-f", proxy_name])
            if getattr(runtime, "network", ""):
                _best_effort(docker, ["network", "rm", "-f", runtime.network])
        if self.inner is None:
            return None
        return self.inner.close(binding)


def _best_effort(docker: str, args: list[str]) -> None:
    try:
        _run(docker, args)
    except HarnessError:
        pass


def _split_host_port(address: str) -> tuple[str, str]:
    """Minimal ``net.SplitHostPort`` equivalent (host, port)."""

    if address.startswith("["):
        end = address.find("]")
        if end < 0 or end + 1 >= len(address) or address[end + 1] != ":":
            raise ValueError("missing port")
        host = address[1:end]
        port = address[end + 2:]
        if not host or not port:
            raise ValueError("missing port")
        return host, port
    index = address.rfind(":")
    if index <= 0 or index == len(address) - 1:
        raise ValueError("missing port")
    host = address[:index]
    port = address[index + 1:]
    if ":" in host:
        raise ValueError("too many colons")
    return host, port


def ValidateEgressAddresses(addresses: list[str]) -> None:
    """An egress-enforced Run may only address the target by its alias."""

    if not addresses:
        raise HarnessError(
            "egress enforcement requires at least one target address of the "
            f"form {EgressTargetAlias}:<port>"
        )
    for address in addresses:
        try:
            host, _port = _split_host_port(address)
        except ValueError:
            raise HarnessError(
                "egress enforcement requires host:port target addresses, "
                f'have "{address}"'
            ) from None
        if host != EgressTargetAlias:
            raise HarnessError(
                "egress enforcement requires target addresses of the form "
                f'{EgressTargetAlias}:<port>, have "{address}"'
            )


# --- registration -------------------------------------------------------------


def _image_factory(config: Any, owner: str) -> ImageBackend:
    return ImageBackend(
        image=config.image,
        command=list(config.command),
        ports=list(config.ports),
        network=config.network,
        addresses=list(config.addresses),
        owner=owner,
    )


def _compose_factory(config: Any, owner: str) -> ComposeBackend:
    return ComposeBackend(
        file=config.compose_file,
        project_name=config.project_name,
        service=config.service,
        port=config.port,
        addresses=list(config.addresses),
        owner=owner,
    )


def register() -> None:
    """Register the ``image`` and ``compose`` target backends.

    Registration is explicit and idempotent. It is called from
    :mod:`red_harness.adapters` on import so ``config.build_target`` resolves
    the Docker kinds, and tests may call it directly without relying on import
    order.
    """

    from ..config import register_target_backend

    register_target_backend("image", _image_factory)
    register_target_backend("compose", _compose_factory)

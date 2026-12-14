"""The agent-process starter: one Docker container per agent session.

Owner-scoped cleanup is best effort; a process that cannot be started or read
surfaces as :class:`ProcessExit`, never as a silent success."""

from __future__ import annotations

import os
import subprocess
import threading
from typing import Any, Optional

from ...core import HarnessError
from ...core.agent import ExitStatus, Process, ProcessSpec
from .. import naming
from .cli import (
    BuildRunArgsChecked,
    ProcessExit,
    _capture,
    _docker_bin,
    _run,
    default_owner,
)

__all__ = [
    "New",
    "NewWithOwner",
    "Runner",
]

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

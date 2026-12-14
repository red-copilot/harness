"""Target provisioners: image, compose and external.

Target authorization identity (:class:`TargetSpec`) is separate from the runtime
binding (:class:`TargetRuntime`); provisioners only add runtime details and copy
the authorized id/isolation."""

from __future__ import annotations

import json
import os
import tempfile
from dataclasses import dataclass, field
from typing import Any, Optional

from ...core import HarnessError, TargetBinding, TargetRuntime
from .. import naming
from .cli import (
    _capture,
    _docker_bin,
    _run,
    owner_label,
)

__all__ = [
    "ComposeBackend",
    "ExternalBackend",
    "ImageBackend",
    "_compose_factory",
    "_image_factory",
]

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

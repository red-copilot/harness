"""Egress enforcement: an allowlist proxy in front of the target.

Only the declared targets and the model gateway are reachable; the check is an
execution point, not a prompt. Address validation fails closed on a malformed
entry rather than widening the allowlist."""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any

from ...core import HarnessError, TargetBinding
from .. import naming
from .cli import EgressTargetAlias, _docker_bin, _run, owner_label

__all__ = [
    "EgressProvisioner",
    "EgressSpec",
    "ValidateEgressAddresses",
]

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
        original_network = runtime.network
        egress = None
        try:
            egress = self._start(request, binding)
            if original_network:
                _run(
                    _docker_bin(self.spec.docker),
                    ["network", "disconnect", original_network, runtime.container_name],
                )
        except Exception:
            docker = _docker_bin(self.spec.docker)
            if egress is not None:
                _best_effort(
                    docker,
                    ["network", "disconnect", egress.network, runtime.container_name],
                )
                _best_effort(docker, ["rm", "-f", egress.proxy_name])
                _best_effort(docker, ["network", "rm", "-f", egress.network])
            try:
                self.inner.close(binding)
            except Exception:
                pass
            raise
        runtime.original_network = original_network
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
            _best_effort(docker, ["network", "disconnect", network, container])
            _best_effort(docker, ["network", "rm", "-f", network])
            raise HarnessError(f"start egress proxy: {err}") from err
        try:
            _run(docker, ["network", "connect", network, proxy_name])
        except HarnessError as err:
            _best_effort(docker, ["rm", "-f", proxy_name])
            _best_effort(docker, ["network", "disconnect", network, container])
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
            container = getattr(runtime, "container_name", "")
            network = getattr(runtime, "network", "")
            if container and network:
                _best_effort(docker, ["network", "disconnect", network, container])
            _best_effort(docker, ["rm", "-f", proxy_name])
            if network:
                _best_effort(docker, ["network", "rm", "-f", network])
            runtime.network = getattr(runtime, "original_network", "")
            runtime.egress_proxy = ""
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

"""Target specification, binding and authorization."""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Optional

from .errors import HarnessError

__all__ = [
    "IsolationMode",
    "Mount",
    "Task",
    "TargetRuntime",
    "TargetSpec",
    "TargetBinding",
    "ResourceSpec",
    "AgentDescriptor",
    "VerifierDescriptor",
    "target_fingerprint",
    "validate_target_binding",
    "authorize_target",
]


# --- target -------------------------------------------------------------------
class IsolationMode:
    CALLER_MANAGED = "caller_managed"

@dataclass
class Mount:
    source: str
    destination: str
    read_only: bool = False

@dataclass
class Task:
    id: str
    objective: str
    accept_pattern: str = ""

@dataclass
class TargetRuntime:
    container_name: str = ""
    network: str = ""
    egress_proxy: str = ""
    original_network: str = ""
    compose_project: str = ""
    compose_file: str = ""
    compose_override: str = ""

@dataclass
class TargetSpec:
    id: str
    isolation: str
    addresses: list[str] = field(default_factory=list)

@dataclass
class TargetBinding:
    target_id: str
    isolation: str = ""
    addresses: list[str] = field(default_factory=list)
    runtime: Optional[TargetRuntime] = None

@dataclass
class ResourceSpec:
    cpus: str = ""
    memory: str = ""
    pids_limit: int = 0

@dataclass
class AgentDescriptor:
    """Runtime-independent portion of an agent (Go ``AgentDescriptor``).

    Command/env/cap lists live only when declared so the manifest digest omits
    empty ones the way Go ``omitempty`` does.
    """

    id: str
    image: str = ""
    command: list[str] = field(default_factory=list)
    env: dict[str, str] = field(default_factory=dict)
    env_from: list[str] = field(default_factory=list)
    mounts: list[Mount] = field(default_factory=list)
    network: str = ""
    cap_add: list[str] = field(default_factory=list)
    resources: ResourceSpec = field(default_factory=ResourceSpec)
    runtime: Any = None

@dataclass
class VerifierDescriptor:
    id: str
    config_digest: str = ""

def target_fingerprint(target: TargetSpec) -> str:
    return target.id.strip()

def validate_target_binding(spec: TargetSpec, binding: TargetBinding) -> None:
    identity = target_fingerprint(spec)
    if not identity:
        raise HarnessError("target.id is required")
    if binding.target_id.strip() != identity:
        raise HarnessError(
            f"target binding id {binding.target_id!r} does not match authorized target {identity!r}"
        )
    isolation = binding.isolation or spec.isolation
    if isolation != spec.isolation:
        raise HarnessError(
            f"target binding isolation {isolation!r} does not match authorized isolation {spec.isolation!r}"
        )

def _target_host(value: str) -> str:
    value = value.strip()
    if "://" in value:
        from urllib.parse import urlparse

        parsed = urlparse(value)
        if parsed.hostname:
            return parsed.hostname.lower()
    if ":" in value:
        from urllib.parse import urlparse

        parsed = urlparse("//" + value)
        if parsed.hostname:
            return parsed.hostname.lower()
    return value.lower()

def authorize_target(value: str, target: TargetBinding) -> bool:
    value = value.strip()
    if not value:
        return False
    if value.lower() == target.target_id.lower():
        return True
    value_host = _target_host(value)
    for address in target.addresses:
        if value.lower() == address.lower():
            return True
        if value_host and value_host.lower() == _target_host(address).lower():
            return True
    return False

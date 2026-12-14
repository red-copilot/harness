"""Adapter registries and built-in composition wiring."""

from __future__ import annotations

from typing import Any, Callable

from ..core import HarnessError
from .target import TargetFileConfig

# --- adapter registries -------------------------------------------------------

TargetBackendFactory = Callable[[TargetFileConfig, str], Any]
AgentRuntimeFactory = Callable[[Any, Any], Any]

_TARGET_BACKENDS: dict[str, TargetBackendFactory] = {}
_AGENT_RUNTIMES: dict[str, AgentRuntimeFactory] = {}


def register_target_backend(kind: str, factory: TargetBackendFactory) -> None:
    _TARGET_BACKENDS[kind.lower()] = factory


def register_agent_runtime(kind: str, factory: AgentRuntimeFactory) -> None:
    _AGENT_RUNTIMES[kind.lower()] = factory


def _registered_target_kinds() -> str:
    return ", ".join(sorted(kind for kind in _TARGET_BACKENDS if kind))


def _registered_runtime_kinds() -> str:
    return ", ".join(sorted(kind for kind in _AGENT_RUNTIMES if kind))


def build_target(config: TargetFileConfig, owner: str) -> Any:
    kind = config.kind.lower()
    if kind in ("", "external"):
        return None
    factory = _TARGET_BACKENDS.get(kind)
    if factory is None:
        raise HarnessError(
            f"unsupported target kind {config.kind!r} "
            f"(registered: {_registered_target_kinds()})"
        )
    return factory(config, owner)


def build_runtime(raw: Any, starter: Any) -> Any:
    kind = ""
    if isinstance(raw, dict):
        kind = str(raw.get("type") or "")
    # Pi is the default runtime when the file declares none, matching the Go
    # registry's empty-key entry.
    lookup = kind.lower() or "pi"
    factory = _AGENT_RUNTIMES.get(lookup)
    if factory is None:
        raise HarnessError(
            f"unsupported agent runtime {kind!r} "
            f"(registered: {_registered_runtime_kinds()})"
        )
    return factory(raw, starter)


def install_builtin_adapters() -> None:
    """Install the built-in Docker and Pi adapter factories.

    The composition root owns this wiring: adapters expose pure factory
    registration functions and never import this module. Idempotent, so tests
    may call it again.
    """

    from ..adapters import register as register_adapters

    register_adapters(register_agent_runtime, register_target_backend)

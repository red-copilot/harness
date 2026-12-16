"""Strict run/preset configuration decoding and adapter composition.

Port of ``internal/config/config.go`` and ``registry.go``. Decoding is
fail-closed: legacy v1 keys, unknown fields and unsupported api versions are
rejected before any Run is created.

The aggregate modules are ``decode`` (strict decode helpers), ``policy``
(policy/scope/budget schema), ``target`` and ``agent`` (execution specs),
``loader`` (top-level file schema and loader), ``bindings`` (platform
bindings) and ``registry`` (adapter registries and composition); this package
re-exports the historical single-module import surface.
"""

from __future__ import annotations

from .agent import AgentFileSpec
from .bindings import _cyberarena_platform, _cyberarena_verifier
from .decode import _config_string_list, _duration_seconds, _parse_rfc3339, _reject_unknown
from .loader import LEGACY_KEYS, FileConfig, _compose_agent, load_config, load_intent_graph
from .policy import (
    BudgetFile,
    EgressFileConfig,
    PolicyFile,
    ScopeFileConfig,
    ScopePolicyFile,
    VerificationPolicyFile,
)
from .registry import (
    _AGENT_RUNTIMES,
    _TARGET_BACKENDS,
    AgentRuntimeFactory,
    TargetBackendFactory,
    _registered_runtime_kinds,
    _registered_target_kinds,
    build_runtime,
    build_target,
    install_builtin_adapters,
    register_agent_runtime,
    register_target_backend,
)
from .target import TargetFileConfig

__all__ = [
    "AgentFileSpec",
    "AgentRuntimeFactory",
    "BudgetFile",
    "EgressFileConfig",
    "FileConfig",
    "LEGACY_KEYS",
    "PolicyFile",
    "ScopeFileConfig",
    "ScopePolicyFile",
    "TargetBackendFactory",
    "TargetFileConfig",
    "VerificationPolicyFile",
    "build_runtime",
    "build_target",
    "install_builtin_adapters",
    "load_config",
    "load_intent_graph",
    "register_agent_runtime",
    "register_target_backend",
]


# Installing the built-in adapters is part of importing the composition root,
# matching the historical single-module import side effect.
install_builtin_adapters()

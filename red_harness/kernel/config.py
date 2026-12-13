"""Kernel configuration and the serializable Run input spec.

Python port of ``engine/kernel/config.go`` (with ``engine.AgentSpec`` from
``engine/agent.go`` folded in because this port only needs its descriptor
shape). Runtime adapters (store, clock, ids, secrets, workspace) are owned by
:mod:`red_harness.kernel.runner`; this module only describes them.

Durations are seconds (floats). Timestamps are timezone-aware UTC datetimes.
"""

from __future__ import annotations

import copy
import json
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Callable, Optional

from ..core import (
    AgentDescriptor,
    HarnessError,
    IsolationMode,
    Mount,
    ResourceSpec,
    RunPolicy,
    ScopeDecision,
    ScopeManifest,
    TargetSpec,
    Task,
    VerifierDescriptor,
    _blank,
    _utc,
    normalize_run_policy,
    validate_run_policy,
)
from ..journal import MANIFEST_SCHEMA_VERSION, Manifest

__all__ = [
    "AgentSpec",
    "Config",
    "Spec",
    "run_session_count",
    "validate_run_spec",
]


@dataclass
class AgentSpec:
    """Runtime-neutral agent inputs (Go ``engine.AgentSpec``).

    ``runtime`` is the adapter factory and never part of the descriptor;
    ``runtime_config`` is the Go ``json.RawMessage`` ``runtime`` JSON field.
    Python holds it as a dict/string; raw bytes are decoded as JSON when a
    descriptor is built.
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
    runtime_config: Any = None
    runtime: Any = None

    def descriptor(self) -> AgentDescriptor:
        """Return the runtime-independent public shape."""
        runtime = self.runtime_config
        if isinstance(runtime, (bytes, bytearray)):
            try:
                runtime = json.loads(bytes(runtime).decode("utf-8"))
            except (ValueError, UnicodeError) as err:
                raise HarnessError(f"agent runtime config is not valid JSON: {err}") from err
        elif isinstance(runtime, str):
            try:
                runtime = json.loads(runtime)
            except ValueError:
                # A non-JSON string stays a string; canonical encoding keeps it
                # opaque and the digest still identifies it.
                pass
        return AgentDescriptor(
            id=self.id,
            image=self.image,
            command=list(self.command),
            env=dict(self.env),
            env_from=list(self.env_from),
            mounts=list(self.mounts),
            network=self.network,
            cap_add=list(self.cap_add),
            resources=copy.deepcopy(self.resources),
            runtime=runtime,
        )


@dataclass
class Config:
    """Configures a Runner (Go ``kernel.Config``).

    ``recovery_guard`` and ``controller_factory`` do not exist in the Go
    kernel struct: the former is the explicit crash-recovery hook this port
    was asked to honour, the latter lets the separately-ported controller be
    injected (the real controller constructs itself from the RunContext).
    """

    store: Any = None
    clock: Any = None
    ids: Any = None
    secrets: Any = None
    workspace: Any = None
    workspace_root: str = ""
    max_sessions: int = 0
    poll_interval: float = 0.0
    close_timeout: float = 0.0
    finalize_timeout: float = 0.0
    recovery_guard: Optional[Callable[[Any], bool]] = None
    controller_factory: Optional[Callable[[Any], Any]] = None
    #: Name resolver for scope-pinned targets (I9). ``callable(host, port) ->
    #: sequence of IP strings``. Injected by the composition root (L6); the
    #: kernel never performs DNS. None fails closed for any scope that
    #: authorises a name rather than a literal address.
    resolver: Optional[Callable[[str, int], Any]] = None


@dataclass
class Spec:
    """Binds serializable Run inputs to runtime adapters.

    Task, target and policy are used only when creating a Run; Resume uses the
    persisted manifest. In ``validate`` the policy is normalized on a copy, so
    a caller's object is never mutated by validation.
    """

    task: Task
    target: TargetSpec
    policy: RunPolicy = field(default_factory=RunPolicy)
    # Scope is the authorization envelope the dispatch gate enforces. None
    # keeps the historical ungated behaviour.
    scope: Optional[ScopeManifest] = None
    reasoner: AgentSpec = field(default_factory=lambda: AgentSpec(id=""))
    executor: AgentSpec = field(default_factory=lambda: AgentSpec(id=""))
    reason_strategy: Any = None
    explore_strategy: Any = None
    provisioner: Any = None
    verifier: Any = None
    verifier_id: str = ""
    verifier_digest: str = ""
    secret_env: list[str] = field(default_factory=list)
    known_secrets: list[str] = field(default_factory=list)
    workspace_root: str = ""
    materialize_skills: Optional[Callable[[str], None]] = None
    # Optional offline intent graph (Intentest retrieval layer). Advisory only:
    # it feeds prompt context and never writes Intents. Kept out of the
    # manifest so it cannot change a Run's persisted identity.
    intent_graph: Any = None

    def validate(self) -> None:
        """Reject incomplete adapter bindings before a Run is created."""
        if _blank(self.task.id):
            raise HarnessError("task.id is required")
        if _blank(self.task.objective):
            raise HarnessError("task.objective is required")
        if _blank(self.target.id):
            raise HarnessError("target.id is required")
        isolation = self.target.isolation or IsolationMode.CALLER_MANAGED
        if isolation != IsolationMode.CALLER_MANAGED:
            raise HarnessError(f"target.isolation {isolation!r} is unsupported")
        if _blank(self.reasoner.id) or self.reasoner.runtime is None:
            raise HarnessError("reasoner id and runtime are required")
        if _blank(self.executor.id) or self.executor.runtime is None:
            raise HarnessError("executor id and runtime are required")
        # A verifier is optional. Without one, a Run succeeds only when the
        # exploration graph proves every goal. With one, its verdict is a
        # required negative check: rejection, error, panic or timeout fails.
        if self.verifier is not None and _blank(self.verifier_digest):
            raise HarnessError(
                "verifier config digest is required when a verifier is configured"
            )
        if self.verifier is None and not _blank(self.verifier_digest):
            raise HarnessError("verifier config digest requires a configured verifier")
        policy = normalize_run_policy(copy.deepcopy(self.policy))
        try:
            validate_run_policy(policy)
        except HarnessError as err:
            raise HarnessError(f"policy: {err}") from err
        if self.scope is None:
            # Requiring a scope without supplying one is a configuration
            # error, not a Run that silently runs ungated.
            if policy.scope_required():
                raise HarnessError(
                    "policy requires a scope manifest but none was supplied"
                )
            return
        try:
            self.scope.validate()
        except HarnessError as err:
            raise HarnessError(f"scope: {err}") from err
        # Declared addresses are checked here when the caller knows them. A
        # target resolved at provision time is checked again by the gate.
        if self.target.addresses:
            decision: ScopeDecision = self.scope.targets_in_scope(self.target.addresses)
            if not decision.allow:
                raise HarnessError(
                    f"scope does not authorize the target: {decision.reason}"
                )

    def manifest(self, run_id: str, at: datetime) -> Manifest:
        """Build the immutable description persisted at creation."""
        policy = normalize_run_policy(copy.deepcopy(self.policy))
        verifier_id = (self.verifier_id or "").strip() or "verifier"
        verifier = VerifierDescriptor(id=verifier_id)
        if self.verifier is not None:
            verifier = VerifierDescriptor(
                id=verifier_id, config_digest=self.verifier_digest
            )
        return Manifest(
            schema_version=MANIFEST_SCHEMA_VERSION,
            run_id=run_id,
            task=self.task,
            target=self.target,
            scope=self.scope,
            policy=policy,
            reasoner=self.reasoner.descriptor(),
            executor=self.executor.descriptor(),
            verifier=verifier,
            created_at=_utc(at),
        )


def run_session_count(policy: RunPolicy) -> int:
    """Number of agent sessions one Run needs: one planner plus one per slot."""
    slots = normalize_run_policy(copy.deepcopy(policy)).exploration.max_concurrent_attempts
    if slots < 1:
        slots = 1
    return 1 + slots


def validate_run_spec(spec: Spec) -> None:
    """Package-level helper kept for callers (Go ``ValidateRunSpec``)."""
    spec.validate()

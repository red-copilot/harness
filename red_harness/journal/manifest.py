"""Run manifest, checkpoint, restore plan and their JSON decoders."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime
from typing import Any, Optional

from ..core import (
    AgentDescriptor,
    EgressPolicy,
    HarnessError,
    RunPolicy,
    ScopeManifest,
    State,
    TargetSpec,
    Task,
    _blank,
    _utc,
    canonical_json,
    dataclass_dict,
    normalize_run_policy,
    sha256_hex,
    validate_run_policy,
)
from .decoders import _dt, _state_from
from .projection import Board, _board_from
from .records import CHECKPOINT_SCHEMA_VERSION, MANIFEST_SCHEMA_VERSION

__all__ = [
    "Manifest",
    "Checkpoint",
    "Restored",
    "manifest_from_dict",
    "checkpoint_from_dict",
]


def _task_dict(task: Task) -> dict[str, Any]:
    data: dict[str, Any] = {"id": task.id, "objective": task.objective}
    if task.accept_pattern:
        data["accept_pattern"] = task.accept_pattern
    return data


def _target_dict(target: TargetSpec) -> dict[str, Any]:
    data: dict[str, Any] = {"id": target.id, "isolation": target.isolation}
    if target.addresses:
        data["addresses"] = list(target.addresses)
    return data


def _agent_dict(agent: AgentDescriptor) -> dict[str, Any]:
    data: dict[str, Any] = {"id": agent.id}
    if agent.image:
        data["image"] = agent.image
    if agent.command:
        data["command"] = list(agent.command)
    if agent.env:
        data["env"] = dict(agent.env)
    if agent.env_from:
        data["env_from"] = list(agent.env_from)
    if agent.mounts:
        data["mounts"] = [
            {"source": m.source, "destination": m.destination, "read_only": m.read_only}
            for m in agent.mounts
        ]
    if agent.network:
        data["network"] = agent.network
    if agent.cap_add:
        data["cap_add"] = list(agent.cap_add)
    resources: dict[str, Any] = {}
    if agent.resources.cpus:
        resources["cpus"] = agent.resources.cpus
    if agent.resources.memory:
        resources["memory"] = agent.resources.memory
    if agent.resources.pids_limit:
        resources["pids_limit"] = agent.resources.pids_limit
    if resources:
        data["resources"] = resources
    if agent.runtime is not None:
        data["runtime"] = agent.runtime
    return data


def _verifier_dict(verifier: Any) -> dict[str, Any]:
    data: dict[str, Any] = {"id": verifier.id}
    if verifier.config_digest:
        data["config_digest"] = verifier.config_digest
    return data


def _policy_dict(policy: RunPolicy) -> dict[str, Any]:
    # Normalize first so defaults match Go's NormalizeRunPolicy, then encode
    # with Go ``omitempty`` semantics through the shared dataclass encoder.
    return dataclass_dict(normalize_run_policy(policy))


@dataclass
class Manifest:
    schema_version: int
    run_id: str
    task: Task
    target: TargetSpec
    policy: RunPolicy
    reasoner: AgentDescriptor
    executor: AgentDescriptor
    verifier: Any
    created_at: datetime
    scope: Optional[ScopeManifest] = None

    def validate(self) -> None:
        if self.schema_version != MANIFEST_SCHEMA_VERSION:
            raise HarnessError(
                f"unsupported manifest schema_version {self.schema_version} (want {MANIFEST_SCHEMA_VERSION})"
            )
        if _blank(self.run_id):
            raise HarnessError("manifest run_id is required")
        if _blank(self.task.id) or _blank(self.task.objective):
            raise HarnessError("manifest task id and objective are required")
        if _blank(self.target.id):
            raise HarnessError("manifest target id is required")
        isolation = self.target.isolation or "caller_managed"
        if isolation != "caller_managed":
            raise HarnessError(f"manifest target isolation {isolation!r} is unsupported")
        if _blank(self.reasoner.id):
            raise HarnessError("manifest reasoner id is required")
        if _blank(self.executor.id):
            raise HarnessError("manifest executor id is required")
        if _blank(self.verifier.id):
            raise HarnessError("manifest verifier id is required")
        if self.created_at is None:
            raise HarnessError("manifest created_at is required")
        if self.scope is not None:
            self.scope.validate()
        budget = self.policy.budget
        if (
            budget.wall_time < 0
            or budget.max_tokens < 0
            or budget.max_model_calls < 0
            or budget.max_tool_calls < 0
            or budget.max_cost_usd < 0
        ):
            raise HarnessError("manifest budget values must not be negative")
        validate_run_policy(normalize_run_policy(self.policy))

    def normalized(self) -> "Manifest":
        import copy

        clone = copy.deepcopy(self)
        if not clone.target.isolation:
            clone.target.isolation = "caller_managed"
        clone.policy = normalize_run_policy(clone.policy)
        clone.created_at = _utc(clone.created_at)
        return clone

    def canonical_dict(self) -> dict[str, Any]:
        m = self.normalized()
        data: dict[str, Any] = {
            "schema_version": m.schema_version,
            "run_id": m.run_id,
            "task": _task_dict(m.task),
            "target": _target_dict(m.target),
            "policy": _policy_dict(m.policy),
            "reasoner": _agent_dict(m.reasoner),
            "executor": _agent_dict(m.executor),
            "verifier": _verifier_dict(m.verifier),
            "created_at": _utc(m.created_at).isoformat().replace("+00:00", "Z"),
        }
        if m.scope is not None:
            data["scope"] = m.scope.to_dict()
        return data

    def canonical_json(self) -> bytes:
        return canonical_json(self.canonical_dict())

    def digest(self) -> str:
        self.validate()
        return sha256_hex(self.canonical_json())


@dataclass
class Checkpoint:
    schema_version: int
    state: State
    board: "Board"

    def validate(self) -> None:
        if self.schema_version != CHECKPOINT_SCHEMA_VERSION:
            raise HarnessError(
                f"unsupported checkpoint schema_version {self.schema_version} (want {CHECKPOINT_SCHEMA_VERSION})"
            )
        self.state.validate()
        self.board.validate()
        if self.board.run_id != self.state.run_id:
            raise HarnessError(
                f"checkpoint board run_id {self.board.run_id!r} does not match state {self.state.run_id!r}"
            )
        if len(self.state.head_hash) != 64:
            raise HarnessError("checkpoint state head_hash is required")

    def canonical_json(self) -> bytes:
        return canonical_json({"schema_version": self.schema_version, "state": self.state, "board": self.board})

    def digest(self) -> str:
        self.validate()
        return sha256_hex(self.canonical_json())


@dataclass
class Restored:
    manifest: Manifest
    state: State
    board: "Board"
    head_seq: int
    head_hash: str


def _resource_from(data: dict) -> Any:
    from ..core import ResourceSpec

    return ResourceSpec(
        cpus=data.get("cpus", ""),
        memory=data.get("memory", ""),
        pids_limit=int(data.get("pids_limit", 0)),
    )


def _agent_from(data: dict) -> AgentDescriptor:
    from ..core import Mount

    mounts = [
        Mount(source=m["source"], destination=m["destination"], read_only=bool(m.get("read_only", False)))
        for m in data.get("mounts") or []
    ]
    return AgentDescriptor(
        id=data["id"],
        image=data.get("image", ""),
        command=list(data.get("command") or []),
        env=dict(data.get("env") or {}),
        env_from=list(data.get("env_from") or []),
        mounts=mounts,
        network=data.get("network", ""),
        cap_add=list(data.get("cap_add") or []),
        resources=_resource_from(data.get("resources") or {}),
        runtime=data.get("runtime"),
    )


def _scope_from(data: dict) -> ScopeManifest:
    return ScopeManifest(
        id=data["id"],
        authorization_ref=data["authorization_ref"],
        customer=data.get("customer", ""),
        engagement=data.get("engagement", ""),
        cidrs=list(data.get("cidrs") or []),
        domains=list(data.get("domains") or []),
        ports=[int(p) for p in data.get("ports") or []],
        exclusions=list(data.get("exclusions") or []),
        not_before=_dt(data.get("not_before")),
        not_after=_dt(data.get("not_after")),
        max_rate_per_minute=int(data.get("max_rate_per_minute", 0)),
        allowed_classes=list(data.get("allowed_classes") or []),
        denied_techniques=list(data.get("denied_techniques") or []),
        data_handling=data.get("data_handling", ""),
        egress=(
            EgressPolicy(**data["egress"])
            if isinstance(data.get("egress"), dict)
            else None
        ),
    )


def _policy_from(data: dict) -> RunPolicy:
    from ..core import (
        Budget,
        ContextPolicy,
        EvidencePolicy,
        ExplorationPolicy,
        ScopePolicy,
        VerificationPolicy,
    )

    policy = RunPolicy()
    if data.get("budget"):
        policy.budget = Budget(**data["budget"])
    if data.get("exploration"):
        exp = ExplorationPolicy()
        for key, val in data["exploration"].items():
            if hasattr(exp, key):
                setattr(exp, key, val)
        policy.exploration = exp
    if data.get("context"):
        ctx = ContextPolicy()
        for key, val in data["context"].items():
            if hasattr(ctx, key):
                setattr(ctx, key, val)
        policy.context = ctx
    if data.get("evidence"):
        ev = EvidencePolicy()
        for key, val in data["evidence"].items():
            if hasattr(ev, key):
                setattr(ev, key, val)
        policy.evidence = ev
    if data.get("scope") is not None:
        policy.scope = ScopePolicy(required=bool(data["scope"].get("required", False)))
    if data.get("verification") is not None:
        policy.verification = VerificationPolicy(min_level_for_success=int(data["verification"].get("min_level_for_success", 0)))
    return policy


def manifest_from_dict(data: dict) -> Manifest:
    """Reconstruct a Manifest from its canonical JSON encoding."""
    from ..core import VerifierDescriptor

    return Manifest(
        schema_version=int(data["schema_version"]),
        run_id=data["run_id"],
        task=Task(id=data["task"]["id"], objective=data["task"]["objective"], accept_pattern=data["task"].get("accept_pattern", "")),
        target=TargetSpec(
            id=data["target"]["id"],
            isolation=data["target"].get("isolation", "caller_managed"),
            addresses=list(data["target"].get("addresses") or []),
        ),
        policy=_policy_from(data.get("policy") or {}),
        reasoner=_agent_from(data["reasoner"]),
        executor=_agent_from(data["executor"]),
        verifier=VerifierDescriptor(id=data["verifier"]["id"], config_digest=data["verifier"].get("config_digest", "")),
        created_at=_dt(data["created_at"]),
        scope=_scope_from(data["scope"]) if data.get("scope") is not None else None,
    )


def checkpoint_from_dict(data: dict) -> Checkpoint:
    return Checkpoint(
        schema_version=int(data["schema_version"]),
        state=_state_from(data["state"]),
        board=_board_from(data["board"]),
    )

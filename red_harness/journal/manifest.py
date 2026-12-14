"""Run manifest, checkpoint, restore plan and their JSON decoders."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any

from ..core import (
    AgentDescriptor,
    Checkpoint,
    EgressPolicy,
    Manifest,
    RunPolicy,
    ScopeManifest,
    State,
    TargetSpec,
    Task,
)
from .decoders import _dt, _state_from
from .projection import Board, _board_from

__all__ = [
    "Manifest",
    "Checkpoint",
    "Restored",
    "manifest_from_dict",
    "checkpoint_from_dict",
]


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

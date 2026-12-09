"""Run manifest, checkpoint and their canonical digests."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime
from typing import Any, Optional

from .constants import CHECKPOINT_SCHEMA_VERSION, MANIFEST_SCHEMA_VERSION
from .errors import HarnessError
from .policy import RunPolicy, normalize_run_policy, validate_run_policy
from .scope import ScopeManifest
from .state import State
from .target import AgentDescriptor, IsolationMode, TargetSpec, Task, VerifierDescriptor
from .util import _blank, _utc, canonical_json, dataclass_dict, sha256_hex

__all__ = [
    "Manifest",
    "Checkpoint",
]


# --- manifest (core/manifest.go) ----------------------------------------------
@dataclass
class Manifest:
    """The immutable, redacted Run plan persisted at creation.

    Resume uses this, never a caller-supplied spec. The canonical encoding is
    the journal's genesis ``prev_hash``; new fields must stay optional so a
    stored manifest keeps its exact digest (Go compatibility rule).
    """

    schema_version: int
    run_id: str
    task: Task
    target: TargetSpec
    policy: RunPolicy
    reasoner: AgentDescriptor
    executor: AgentDescriptor
    verifier: VerifierDescriptor
    created_at: datetime
    # Nil means the Run predates scoping or the caller did not declare one.
    scope: Optional[ScopeManifest] = None

    def validate(self) -> None:
        if self.schema_version != MANIFEST_SCHEMA_VERSION:
            raise HarnessError(
                f"unsupported manifest schema_version {self.schema_version} "
                f"(want {MANIFEST_SCHEMA_VERSION})"
            )
        if _blank(self.run_id):
            raise HarnessError("manifest run_id is required")
        if _blank(self.task.id) or _blank(self.task.objective):
            raise HarnessError("manifest task id and objective are required")
        if _blank(self.target.id):
            raise HarnessError("manifest target id is required")
        isolation = self.target.isolation or IsolationMode.CALLER_MANAGED
        if isolation != IsolationMode.CALLER_MANAGED:
            raise HarnessError(f"manifest target isolation {isolation!r} is unsupported")
        if _blank(self.reasoner.id):
            raise HarnessError("manifest reasoner id is required")
        if _blank(self.executor.id):
            raise HarnessError("manifest executor id is required")
        if _blank(self.verifier.id):
            raise HarnessError("manifest verifier id is required")
        if self.created_at is None:
            raise HarnessError("manifest created_at is required")
        # The scope is validated structurally only. Its validity window is
        # checked at creation time, never at load time: an expired Run must
        # stay readable.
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
        """Fill defaulted isolation, policy and UTC time so semantically equal
        manifests share one digest. The receiver is not mutated."""
        import copy

        clone = copy.deepcopy(self)
        if not clone.target.isolation:
            clone.target.isolation = IsolationMode.CALLER_MANAGED
        clone.policy = normalize_run_policy(clone.policy)
        clone.created_at = _utc(clone.created_at)
        return clone

    def canonical_dict(self) -> dict[str, Any]:
        manifest = self.normalized()
        data: dict[str, Any] = {
            "schema_version": manifest.schema_version,
            "run_id": manifest.run_id,
            "task": dataclass_dict(manifest.task),
            "target": dataclass_dict(manifest.target),
            "policy": dataclass_dict(manifest.policy),
            "reasoner": dataclass_dict(manifest.reasoner),
            "executor": dataclass_dict(manifest.executor),
            "verifier": dataclass_dict(manifest.verifier),
            "created_at": _utc(manifest.created_at).isoformat().replace("+00:00", "Z"),
        }
        if manifest.scope is not None:
            data["scope"] = manifest.scope.to_dict()
        return data

    def canonical_json(self) -> bytes:
        return canonical_json(self.canonical_dict())

    def digest(self) -> str:
        self.validate()
        return sha256_hex(self.canonical_json())

# --- checkpoint (core/checkpoint.go) ------------------------------------------
@dataclass
class Checkpoint:
    """A versioned board/state snapshot anchored to a journal head."""

    schema_version: int
    state: State
    board: Any

    def validate(self) -> None:
        if self.schema_version != CHECKPOINT_SCHEMA_VERSION:
            raise HarnessError(
                f"unsupported checkpoint schema_version {self.schema_version} "
                f"(want {CHECKPOINT_SCHEMA_VERSION})"
            )
        try:
            self.state.validate()
        except HarnessError as err:
            raise HarnessError(f"checkpoint state: {err}") from err
        validate_board = getattr(self.board, "validate", None)
        if validate_board is None:
            raise HarnessError("checkpoint board is required")
        try:
            validate_board()
        except HarnessError as err:
            raise HarnessError(f"checkpoint board: {err}") from err
        if self.board.run_id != self.state.run_id:
            raise HarnessError(
                f"checkpoint board run_id {self.board.run_id!r} does not match state {self.state.run_id!r}"
            )
        if len(self.state.head_hash) != 64:
            raise HarnessError("checkpoint state head_hash is required")

    def canonical_json(self) -> bytes:
        return canonical_json(
            {
                "schema_version": self.schema_version,
                "state": self.state,
                "board": self.board,
            }
        )

    def digest(self) -> str:
        self.validate()
        return sha256_hex(self.canonical_json())

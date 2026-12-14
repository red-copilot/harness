"""Strict request models.

The execution configuration (image, command, mounts, network, environment and
verifier path) is server-authored in presets. A request may only select a
preset and a target, describe the task and adjust the safe policy subset.
Every model sets ``extra="forbid"`` so an attempt to smuggle an execution
field fails closed with ``invalid_request``.
"""

from __future__ import annotations

from typing import Any, Optional

from pydantic import BaseModel, ConfigDict, Field, field_validator


class StrictModel(BaseModel):
    model_config = ConfigDict(extra="forbid", str_strip_whitespace=True)


class PolicyOverrides(StrictModel):
    """Safe policy subset a caller may override on top of a preset."""

    max_total_intents: Optional[int] = Field(default=None, ge=1, le=1000)
    max_attempts_per_intent: Optional[int] = Field(default=None, ge=1, le=50)
    max_concurrent_attempts: Optional[int] = Field(default=None, ge=1, le=16)
    max_tool_calls_per_attempt: Optional[int] = Field(default=None, ge=1, le=1000)
    max_wall_time_per_attempt_seconds: Optional[float] = Field(
        default=None, gt=0, le=86400
    )
    wall_time_seconds: Optional[int] = Field(default=None, ge=1, le=86400)


class TaskInput(StrictModel):
    id: Optional[str] = Field(default=None, max_length=120)
    objective: str = Field(min_length=1, max_length=8000)
    accept_pattern: Optional[str] = Field(default=None, max_length=500)

    @field_validator("id")
    @classmethod
    def _check_id(cls, value: Optional[str]) -> Optional[str]:
        if value is None:
            return None
        if not value or any(
            ch not in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"
            for ch in value
        ):
            raise ValueError("task.id may only contain letters, digits, '.', '_' and '-'")
        return value


class StartRunRequest(StrictModel):
    preset_id: str = Field(min_length=1, max_length=80)
    target_id: str = Field(min_length=1, max_length=120)
    task: TaskInput
    policy: Optional[PolicyOverrides] = None
    idempotency_key: Optional[str] = Field(default=None, max_length=128)


class HintRequest(StrictModel):
    text: str = Field(min_length=1, max_length=4096)


class ResumeRequest(StrictModel):
    idempotency_key: Optional[str] = Field(default=None, max_length=128)


class TargetCreate(StrictModel):
    id: Optional[str] = Field(default=None, max_length=64)
    name: str = Field(min_length=1, max_length=120)
    addresses: list[str] = Field(min_length=1, max_length=16)
    notes: Optional[str] = Field(default=None, max_length=1000)

    @field_validator("id")
    @classmethod
    def _check_id(cls, value: Optional[str]) -> Optional[str]:
        if value is None:
            return None
        if not value or any(
            ch not in "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"
            for ch in value
        ):
            raise ValueError("target.id may only contain letters, digits, '.', '_' and '-'")
        return value


class TargetPatch(StrictModel):
    name: Optional[str] = Field(default=None, min_length=1, max_length=120)
    addresses: Optional[list[str]] = Field(default=None, min_length=1, max_length=16)
    notes: Optional[str] = Field(default=None, max_length=1000)

    def changes(self) -> dict[str, Any]:
        return self.model_dump(exclude_unset=True)

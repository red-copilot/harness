"""File-level policy, scope, egress and budget config types."""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any, Optional

from ..core import (
    Budget,
    EgressPolicy,
    ExplorationPolicy,
    HarnessError,
    RunPolicy,
    ScopeManifest,
    ScopePolicy,
    VerificationPolicy,
    default_run_policy,
    normalize_run_policy,
)
from .decode import _duration_seconds, _parse_rfc3339, _reject_unknown


@dataclass
class ScopePolicyFile:
    required: bool = False

    @classmethod
    def from_dict(cls, data: dict) -> "ScopePolicyFile":
        _reject_unknown(data, {"required"}, "policy.scope")
        return cls(required=bool(data.get("required", False)))


@dataclass
class VerificationPolicyFile:
    min_level_for_success: int = 0

    @classmethod
    def from_dict(cls, data: dict) -> "VerificationPolicyFile":
        _reject_unknown(data, {"min_level_for_success"}, "policy.verification")
        return cls(min_level_for_success=int(data.get("min_level_for_success") or 0))


@dataclass
class PolicyFile:
    max_total_intents: int = 0
    max_attempts_per_intent: int = 0
    max_tool_calls_per_attempt: int = 0
    max_wall_time_per_attempt: float = 0.0
    max_concurrent_attempts: int = 0
    max_proposals: int = 0
    hint_file: str = ""
    settle_grace: float = 0.0
    stop_signal_file: str = ""
    conclude_timeout: float = 0.0
    stagnation_rounds: int = 0
    max_reasoner_tool_calls: int = 0
    max_reasoner_wall_time: float = 0.0
    max_reasoner_failures: int = 0
    max_authority_observe_failures: int = 0
    planner_heartbeat: float = 0.0
    engine_poll_interval: float = 0.0
    drain_timeout: float = 0.0
    abort_timeout: float = 0.0
    scope: Optional[ScopePolicyFile] = None
    verification: Optional[VerificationPolicyFile] = None

    _KEYS = {
        "max_total_intents",
        "max_attempts_per_intent",
        "max_tool_calls_per_attempt",
        "max_wall_time_per_attempt",
        "max_concurrent_attempts",
        "max_proposals",
        "hint_file",
        "settle_grace",
        "stop_signal_file",
        "conclude_timeout",
        "stagnation_rounds",
        "max_reasoner_tool_calls",
        "max_reasoner_wall_time",
        "max_reasoner_failures",
        "max_authority_observe_failures",
        "planner_heartbeat",
        "engine_poll_interval",
        "drain_timeout",
        "abort_timeout",
        "scope",
        "verification",
    }
    _DURATIONS = {
        "max_wall_time_per_attempt",
        "settle_grace",
        "conclude_timeout",
        "max_reasoner_wall_time",
        "planner_heartbeat",
        "engine_poll_interval",
        "drain_timeout",
        "abort_timeout",
    }
    _INTS = {
        "max_total_intents",
        "max_attempts_per_intent",
        "max_tool_calls_per_attempt",
        "max_concurrent_attempts",
        "max_proposals",
        "stagnation_rounds",
        "max_reasoner_tool_calls",
        "max_reasoner_failures",
        "max_authority_observe_failures",
    }

    @classmethod
    def from_dict(cls, data: dict) -> "PolicyFile":
        data = data or {}
        _reject_unknown(data, cls._KEYS, "policy")
        values: dict[str, Any] = {}
        for key in cls._INTS:
            values[key] = int(data.get(key) or 0)
        for key in cls._DURATIONS:
            values[key] = _duration_seconds(data.get(key))
        for key in ("hint_file", "stop_signal_file"):
            values[key] = str(data.get(key) or "")
        if data.get("scope") is not None:
            values["scope"] = ScopePolicyFile.from_dict(data["scope"])
        if data.get("verification") is not None:
            values["verification"] = VerificationPolicyFile.from_dict(data["verification"])
        return cls(**values)

    def to_run_policy(self) -> RunPolicy:
        policy = default_run_policy()
        policy.exploration = ExplorationPolicy(
            max_total_intents=self.max_total_intents,
            max_attempts_per_intent=self.max_attempts_per_intent,
            max_tool_calls_per_attempt=self.max_tool_calls_per_attempt,
            max_wall_time_per_attempt=self.max_wall_time_per_attempt,
            max_concurrent_attempts=self.max_concurrent_attempts,
            max_proposals=self.max_proposals,
            hint_file=self.hint_file,
            settle_grace=self.settle_grace,
            stop_signal_file=self.stop_signal_file,
            conclude_timeout=self.conclude_timeout,
            stagnation_rounds=self.stagnation_rounds,
            max_reasoner_tool_calls=self.max_reasoner_tool_calls,
            max_reasoner_wall_time=self.max_reasoner_wall_time,
            max_reasoner_failures=self.max_reasoner_failures,
            max_authority_observe_failures=self.max_authority_observe_failures,
            planner_heartbeat=self.planner_heartbeat,
            engine_poll_interval=self.engine_poll_interval,
            drain_timeout=self.drain_timeout,
            abort_timeout=self.abort_timeout,
        )
        if self.scope is not None:
            policy.scope = ScopePolicy(required=self.scope.required)
        if self.verification is not None:
            policy.verification = VerificationPolicy(
                min_level_for_success=self.verification.min_level_for_success
            )
        return normalize_run_policy(policy)


@dataclass
class EgressFileConfig:
    enforce: bool = False
    allow: list[str] = field(default_factory=list)
    image: str = ""
    proxy_port: int = 0

    @classmethod
    def from_dict(cls, data: dict) -> "EgressFileConfig":
        _reject_unknown(data, {"enforce", "allow", "image", "proxy_port"}, "scope.egress")
        enforce = data.get("enforce", False)
        allow = data.get("allow") or []
        image = data.get("image") or ""
        proxy_port = data.get("proxy_port") or 0
        if not isinstance(enforce, bool):
            raise HarnessError("scope.egress.enforce must be a boolean")
        if not isinstance(allow, list) or any(not isinstance(item, str) for item in allow):
            raise HarnessError("scope.egress.allow must be a list of strings")
        if not isinstance(image, str) or type(proxy_port) is not int:
            raise HarnessError("scope.egress image and proxy_port have invalid types")
        config = cls(
            enforce=enforce,
            allow=list(allow),
            image=image,
            proxy_port=proxy_port,
        )
        EgressPolicy(
            enforce=config.enforce,
            allow=list(config.allow),
            image=config.image,
            proxy_port=config.proxy_port,
        ).validate()
        return config

    def to_policy(self) -> EgressPolicy:
        return EgressPolicy(
            enforce=self.enforce,
            allow=list(self.allow),
            image=self.image,
            proxy_port=self.proxy_port,
        )


@dataclass
class ScopeFileConfig:
    id: str = ""
    customer: str = ""
    engagement: str = ""
    authorization_ref: str = ""
    cidrs: list[str] = field(default_factory=list)
    domains: list[str] = field(default_factory=list)
    ports: list[int] = field(default_factory=list)
    exclusions: list[str] = field(default_factory=list)
    not_before: str = ""
    not_after: str = ""
    max_rate_per_minute: int = 0
    allowed_classes: list[str] = field(default_factory=list)
    denied_techniques: list[str] = field(default_factory=list)
    data_handling: str = ""
    egress: Optional[EgressFileConfig] = None

    _KEYS = {
        "id",
        "customer",
        "engagement",
        "authorization_ref",
        "cidrs",
        "domains",
        "ports",
        "exclusions",
        "not_before",
        "not_after",
        "max_rate_per_minute",
        "allowed_classes",
        "denied_techniques",
        "data_handling",
        "egress",
    }

    @classmethod
    def from_dict(cls, data: dict) -> "ScopeFileConfig":
        data = data or {}
        _reject_unknown(data, cls._KEYS, "scope")
        egress = data.get("egress")
        if egress is not None and not isinstance(egress, dict):
            raise HarnessError("scope.egress must be a mapping")
        return cls(
            id=str(data.get("id") or ""),
            customer=str(data.get("customer") or ""),
            engagement=str(data.get("engagement") or ""),
            authorization_ref=str(data.get("authorization_ref") or ""),
            cidrs=list(data.get("cidrs") or []),
            domains=list(data.get("domains") or []),
            ports=[int(port) for port in (data.get("ports") or [])],
            exclusions=list(data.get("exclusions") or []),
            not_before=str(data.get("not_before") or ""),
            not_after=str(data.get("not_after") or ""),
            max_rate_per_minute=int(data.get("max_rate_per_minute") or 0),
            allowed_classes=[str(item) for item in (data.get("allowed_classes") or [])],
            denied_techniques=list(data.get("denied_techniques") or []),
            data_handling=str(data.get("data_handling") or ""),
            egress=EgressFileConfig.from_dict(egress) if isinstance(egress, dict) else None,
        )

    def to_scope(self) -> Optional[ScopeManifest]:
        manifest = ScopeManifest(
            id=self.id,
            customer=self.customer,
            engagement=self.engagement,
            authorization_ref=self.authorization_ref,
            cidrs=list(self.cidrs),
            domains=list(self.domains),
            ports=list(self.ports),
            exclusions=list(self.exclusions),
            max_rate_per_minute=self.max_rate_per_minute,
            allowed_classes=list(self.allowed_classes),
            denied_techniques=list(self.denied_techniques),
            data_handling=self.data_handling,
            egress=self.egress.to_policy() if self.egress is not None else None,
        )
        if self.not_before:
            manifest.not_before = _parse_rfc3339(self.not_before)
        if self.not_after:
            manifest.not_after = _parse_rfc3339(self.not_after)
        manifest.validate()
        return manifest


@dataclass
class BudgetFile:
    wall_time_seconds: int = 0
    max_tokens: int = 0
    max_tokens_per_call: int = 0
    max_model_calls: int = 0
    max_tool_calls: int = 0
    max_cost_usd: float = 0.0

    _KEYS = {
        "wall_time_seconds",
        "max_tokens",
        "max_tokens_per_call",
        "max_model_calls",
        "max_tool_calls",
        "max_cost_usd",
    }

    @classmethod
    def from_dict(cls, data: dict) -> "BudgetFile":
        data = data or {}
        _reject_unknown(data, cls._KEYS, "budget")
        return cls(
            wall_time_seconds=int(data.get("wall_time_seconds") or 0),
            max_tokens=int(data.get("max_tokens") or 0),
            max_tokens_per_call=int(data.get("max_tokens_per_call") or 0),
            max_model_calls=int(data.get("max_model_calls") or 0),
            max_tool_calls=int(data.get("max_tool_calls") or 0),
            max_cost_usd=float(data.get("max_cost_usd") or 0.0),
        )

    def to_budget(self) -> Budget:
        return Budget(
            wall_time=float(self.wall_time_seconds),
            max_tokens=self.max_tokens,
            max_tokens_per_call=self.max_tokens_per_call,
            max_model_calls=self.max_model_calls,
            max_tool_calls=self.max_tool_calls,
            max_cost_usd=self.max_cost_usd,
        )

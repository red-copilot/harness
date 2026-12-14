"""Strict run/preset configuration decoding and adapter composition.

Port of ``internal/config/config.go`` and ``registry.go``. Decoding is
fail-closed: legacy v1 keys, unknown fields and unsupported api versions are
rejected before any Run is created.
"""

from __future__ import annotations

import os
import re
from dataclasses import dataclass, field
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Callable, Optional

import yaml

from .core import (
    AgentDescriptor,
    Budget,
    EgressPolicy,
    ExplorationPolicy,
    HarnessError,
    IsolationMode,
    Mount,
    ResourceSpec,
    RunPolicy,
    ScopeManifest,
    ScopePolicy,
    TargetSpec,
    Task,
    VerificationPolicy,
    default_run_policy,
    normalize_run_policy,
)
from .runtime import skills_materializer

LEGACY_KEYS = ("workflow", "pi", "agents", "targets", "exploration")


# --- strict decoding helpers --------------------------------------------------


def _reject_unknown(data: dict, allowed: set[str], where: str) -> None:
    unknown = sorted(set(data) - allowed)
    if unknown:
        raise HarnessError(f"decode config: unknown field {unknown[0]!r} in {where}")


def _config_string_list(data: dict, key: str) -> list[str]:
    raw = data.get(key) or []
    if not isinstance(raw, list) or not all(isinstance(item, str) for item in raw):
        raise HarnessError(f"decode config: {key} must be a list of strings")
    return list(raw)


def _duration_seconds(value: Any) -> float:
    """Decode a Go ``time.Duration``: integer nanoseconds or a unit string."""
    if value is None:
        return 0.0
    if isinstance(value, bool):
        raise HarnessError("duration must be a number or a unit string")
    if isinstance(value, (int, float)):
        return float(value) / 1e9
    if isinstance(value, str):
        text = value.strip()
        if not text:
            return 0.0
        # Go duration syntax: sequence of decimal numbers with unit suffixes.
        units = {
            "ns": 1e-9,
            "us": 1e-6,
            "\u00b5s": 1e-6,
            "ms": 1e-3,
            "s": 1.0,
            "m": 60.0,
            "h": 3600.0,
        }
        total = 0.0
        pos = 0
        pattern = re.compile(r"([0-9]*\.?[0-9]+)(ns|us|\u00b5s|ms|s|m|h)")
        for match in pattern.finditer(text):
            if match.start() != pos:
                raise HarnessError(f"invalid duration {value!r}")
            total += float(match.group(1)) * units[match.group(2)]
            pos = match.end()
        if pos != len(text):
            raise HarnessError(f"invalid duration {value!r}")
        return total
    raise HarnessError(f"invalid duration {value!r}")


def _parse_rfc3339(value: str) -> datetime:
    text = value.strip()
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    try:
        parsed = datetime.fromisoformat(text)
    except ValueError as err:
        raise HarnessError(f"invalid RFC3339 time {value!r}") from err
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)


# --- config file types --------------------------------------------------------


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


@dataclass
class TargetFileConfig:
    kind: str = ""
    id: str = ""
    addresses: list[str] = field(default_factory=list)
    isolation: str = ""
    image: str = ""
    command: list[str] = field(default_factory=list)
    ports: list[str] = field(default_factory=list)
    network: str = ""
    compose_file: str = ""
    project_name: str = ""
    service: str = ""
    port: str = ""
    #: Platform-specific block, decoded by the adapter that owns the kind.
    #: Kept opaque here so a new backend never grows this schema.
    platform: Any = None

    _KEYS = {
        "kind",
        "id",
        "addresses",
        "isolation",
        "image",
        "command",
        "ports",
        "network",
        "compose_file",
        "project_name",
        "service",
        "port",
        "platform",
    }

    @classmethod
    def from_dict(cls, data: dict) -> "TargetFileConfig":
        data = data or {}
        _reject_unknown(data, cls._KEYS, "target")
        platform = data.get("platform")
        if platform is not None and not isinstance(platform, dict):
            raise HarnessError("decode config: target.platform must be a mapping")
        raw_addresses = data.get("addresses") or []
        if not isinstance(raw_addresses, list) or not all(
            isinstance(item, str) for item in raw_addresses
        ):
            raise HarnessError("decode config: target.addresses must be a list of strings")
        return cls(
            kind=str(data.get("kind") or ""),
            id=str(data.get("id") or ""),
            addresses=list(raw_addresses),
            isolation=str(data.get("isolation") or ""),
            image=str(data.get("image") or ""),
            command=list(data.get("command") or []),
            ports=list(data.get("ports") or []),
            network=str(data.get("network") or ""),
            compose_file=str(data.get("compose_file") or ""),
            project_name=str(data.get("project_name") or ""),
            service=str(data.get("service") or ""),
            port=str(data.get("port") or ""),
            platform=platform,
        )


@dataclass
class AgentFileSpec:
    id: str = ""
    image: str = ""
    command: list[str] = field(default_factory=list)
    env: dict[str, str] = field(default_factory=dict)
    env_from: list[str] = field(default_factory=list)
    mounts: list[Mount] = field(default_factory=list)
    network: str = ""
    cap_add: list[str] = field(default_factory=list)
    resources: ResourceSpec = field(default_factory=ResourceSpec)
    runtime: Any = None

    _KEYS = {
        "id",
        "image",
        "command",
        "env",
        "env_from",
        "mounts",
        "network",
        "cap_add",
        "resources",
        "runtime",
    }

    @classmethod
    def from_dict(cls, data: dict, where: str) -> "AgentFileSpec":
        data = data or {}
        _reject_unknown(data, cls._KEYS, where)
        raw_mounts = data.get("mounts") or []
        if not isinstance(raw_mounts, list):
            raise HarnessError(f"decode config: {where}.mounts must be a list")
        mounts = []
        for item in raw_mounts:
            if isinstance(item, Mount):
                mounts.append(item)
            elif isinstance(item, dict):
                try:
                    mounts.append(Mount(**item))
                except TypeError as err:
                    raise HarnessError(
                        f"decode config: invalid mount in {where}: {err}"
                    ) from err
            else:
                raise HarnessError(
                    f"decode config: {where}.mounts entries must be mappings"
                )
        resources = data.get("resources")
        return cls(
            id=str(data.get("id") or ""),
            image=str(data.get("image") or ""),
            command=list(data.get("command") or []),
            env={str(k): str(v) for k, v in (data.get("env") or {}).items()},
            env_from=list(data.get("env_from") or []),
            mounts=mounts,
            network=str(data.get("network") or ""),
            cap_add=list(data.get("cap_add") or []),
            resources=ResourceSpec(**resources) if isinstance(resources, dict) else ResourceSpec(),
            runtime=data.get("runtime"),
        )

    def to_harness(self) -> AgentDescriptor:
        return AgentDescriptor(
            id=self.id,
            image=self.image,
            command=list(self.command),
            env=dict(self.env),
            env_from=list(self.env_from),
            mounts=list(self.mounts),
            network=self.network,
            cap_add=list(self.cap_add),
            resources=self.resources,
            runtime=self.runtime,
        )


@dataclass
class FileConfig:
    apiVersion: str = ""
    task: Task = field(default_factory=lambda: Task(id="", objective=""))
    target: TargetFileConfig = field(default_factory=TargetFileConfig)
    scope: Optional[ScopeFileConfig] = None
    reasoner: AgentFileSpec = field(default_factory=AgentFileSpec)
    executor: AgentFileSpec = field(default_factory=AgentFileSpec)
    policy: PolicyFile = field(default_factory=PolicyFile)
    budget: BudgetFile = field(default_factory=BudgetFile)
    secret_env: list[str] = field(default_factory=list)
    workspace_root: str = ""
    verifier: Any = None
    intent_graph: str = ""
    skills: str = ""

    _KEYS = {
        "apiVersion",
        "task",
        "target",
        "scope",
        "reasoner",
        "executor",
        "policy",
        "budget",
        "secret_env",
        "workspace_root",
        "verifier",
        "intent_graph",
        "skills",
    }

    def to_kernel_spec(self, starter: Any = None, owner: str = "") -> Any:
        """Compose the validated file into a kernel ``Spec``.

        Mirrors Go ``FileConfig.ToKernelSpec``: execution adapters come from the
        registries, authorization/scope stay declarative, and an unresolvable
        target kind or runtime fails closed.
        """
        from .kernel.config import Spec

        target = TargetSpec(
            id=self.target.id,
            addresses=list(self.target.addresses),
            isolation=self.target.isolation or IsolationMode.CALLER_MANAGED,
        )
        policy = self.policy.to_run_policy()
        policy.budget = self.budget.to_budget()

        reasoner = _compose_agent(self.reasoner, starter)
        executor = _compose_agent(self.executor, starter)
        scope = self.scope.to_scope() if self.scope is not None else None
        platform, platform_token = _cyberarena_platform(self.target, scope)
        target_provisioner = build_target(self.target, owner)
        if scope is not None and scope.egress is not None and scope.egress.enforce:
            if self.target.kind.lower() != "image" or target_provisioner is None:
                raise HarnessError(
                    "enforced scope egress requires an image target provisioner"
                )
            from .adapters.docker import (
                EgressProvisioner,
                EgressSpec,
                ValidateEgressAddresses,
            )

            ValidateEgressAddresses(target.addresses)
            egress_spec = EgressSpec(
                image=scope.egress.image,
                allow=list(scope.egress.allow),
                proxy_port=scope.egress.proxy_port,
                owner=owner,
            )
            egress_spec.validate()
            target_provisioner = EgressProvisioner(
                inner=target_provisioner, spec=egress_spec
            )

        verifier = None
        verifier_digest = ""
        known_secrets: list[str] = []
        if self.verifier is not None:
            kind = ""
            if isinstance(self.verifier, dict):
                kind = str(self.verifier.get("kind") or "").strip().lower()
            if kind == "cyberarena":
                verifier = _cyberarena_verifier(self.verifier, platform)
                verifier_digest = verifier.binding_digest()
                if self.target.kind.lower() != "cyberarena":
                    raise HarnessError(
                        "verifier kind cyberarena requires target kind cyberarena"
                    )
            else:
                from .adapters.verify import Command

                verifier = Command.from_dict(self.verifier)
                verifier_digest = verifier.binding_digest()
        if platform_token:
            # Registering the value lets the redactor scrub it from journal
            # records, logs and verdict diagnostics without handing it to an
            # agent (``secret_env`` would do that).
            known_secrets.append(platform_token)

        intent_graph = None
        if self.intent_graph:
            from .intentest.retrieval import OfflineIntentGraph

            intent_graph = OfflineIntentGraph.load(self.intent_graph)

        return Spec(
            task=self.task,
            target=target,
            policy=policy,
            scope=scope,
            reasoner=reasoner,
            executor=executor,
            provisioner=target_provisioner,
            verifier=verifier,
            verifier_id="verifier",
            verifier_digest=verifier_digest,
            secret_env=list(self.secret_env),
            known_secrets=known_secrets,
            workspace_root=self.workspace_root,
            intent_graph=intent_graph,
            materialize_skills=skills_materializer(self.skills),
        )


def load_config(path: str | Path) -> FileConfig:
    text = Path(path).read_text(encoding="utf-8")
    try:
        raw = yaml.safe_load(text)
    except yaml.YAMLError as err:
        raise HarnessError(f"decode config: {err}") from err
    if raw is None:
        raw = {}
    if not isinstance(raw, dict):
        raise HarnessError("decode config: top level must be a mapping")
    for legacy in LEGACY_KEYS:
        if legacy in raw:
            raise HarnessError(
                f"legacy key {legacy!r} is unsupported; use apiVersion harness/v4 "
                "(see examples/run.yaml)"
            )
    _reject_unknown(raw, FileConfig._KEYS, "config")

    task_data = raw.get("task") or {}
    if not isinstance(task_data, dict):
        raise HarnessError("decode config: task must be a mapping")
    scope_data = raw.get("scope")
    if scope_data is not None and not isinstance(scope_data, dict):
        raise HarnessError("decode config: scope must be a mapping")
    _reject_unknown(task_data, {"id", "objective", "accept_pattern"}, "task")
    task = Task(
        id=str(task_data.get("id") or ""),
        objective=str(task_data.get("objective") or ""),
        accept_pattern=str(task_data.get("accept_pattern") or ""),
    )
    cfg = FileConfig(
        apiVersion=str(raw.get("apiVersion") or ""),
        task=task,
        target=TargetFileConfig.from_dict(raw.get("target") or {}),
        scope=ScopeFileConfig.from_dict(scope_data) if scope_data is not None else None,
        reasoner=AgentFileSpec.from_dict(raw.get("reasoner") or {}, "reasoner"),
        executor=AgentFileSpec.from_dict(raw.get("executor") or {}, "executor"),
        policy=PolicyFile.from_dict(raw.get("policy") or {}),
        budget=BudgetFile.from_dict(raw.get("budget") or {}),
        secret_env=_config_string_list(raw, "secret_env"),
        workspace_root=str(raw.get("workspace_root") or ""),
        verifier=raw.get("verifier"),
        intent_graph=str(raw.get("intent_graph") or ""),
        skills=str(raw.get("skills") or ""),
    )
    if cfg.intent_graph and not os.path.isabs(cfg.intent_graph):
        # Resolve beside the config file: `harness run --config examples/run.yaml`
        # must find `examples/intent-graph.yaml` from any working directory.
        cfg.intent_graph = str(Path(path).resolve().parent / cfg.intent_graph)
    if cfg.skills and not os.path.isabs(cfg.skills):
        cfg.skills = str(Path(path).resolve().parent / cfg.skills)
    if cfg.skills and not os.path.isdir(cfg.skills):
        raise HarnessError(f"skills directory does not exist: {cfg.skills!r}")
    if not cfg.apiVersion:
        cfg.apiVersion = "harness/v4"
    if cfg.apiVersion != "harness/v4":
        raise HarnessError(f"unsupported apiVersion {cfg.apiVersion!r}")
    if not cfg.target.isolation:
        cfg.target.isolation = IsolationMode.CALLER_MANAGED
    return cfg


def _compose_agent(agent: AgentFileSpec, starter: Any) -> Any:
    from .kernel.config import AgentSpec

    runtime = agent.runtime
    # Go resolves an empty runtime type to the default (Pi) through the
    # registry; an unregistered default therefore fails closed here too.
    factory = build_runtime(runtime, starter)
    return AgentSpec(
        id=agent.id,
        image=agent.image,
        command=list(agent.command),
        env=dict(agent.env),
        env_from=list(agent.env_from),
        mounts=list(agent.mounts),
        network=agent.network,
        cap_add=list(agent.cap_add),
        resources=agent.resources,
        runtime_config=runtime,
        runtime=factory,
    )


# --- platform bindings --------------------------------------------------------


def _cyberarena_platform(
    target: TargetFileConfig, scope: Optional[ScopeManifest]
) -> tuple[Optional[Any], str]:
    """Decode the ``cyberarena`` target binding and resolve its credential.

    The attempt identity is required to equal ``scope.authorization_ref``:
    both are persisted in the manifest, so a resume cannot silently point the
    same Run at a different attempt. The token is resolved once here, before
    any Run exists, and only the value is returned for redaction registration.
    """

    if target.kind.lower() != "cyberarena":
        return None, ""
    if target.platform is None:
        raise HarnessError("target.platform is required for kind cyberarena")
    from .adapters.cyberarena import CyberArenaConfig

    platform = CyberArenaConfig.from_dict(target.platform)
    platform.validate()
    if not platform.challenge:
        raise HarnessError("target.platform.challenge is required for kind cyberarena")
    if platform.challenge != target.id:
        raise HarnessError(
            f"target.platform.challenge {platform.challenge!r} does not match "
            f"target.id {target.id!r}"
        )
    if scope is None:
        raise HarnessError(
            "kind cyberarena requires a scope manifest binding the attempt "
            "(authorization_ref must equal target.platform.attempt)"
        )
    if scope.authorization_ref != platform.attempt:
        raise HarnessError(
            f"scope.authorization_ref {scope.authorization_ref!r} does not match "
            f"target.platform.attempt {platform.attempt!r}"
        )
    if scope.egress is not None and scope.egress.enforce:
        raise HarnessError(
            "kind cyberarena cannot enforce scope egress: the harness owns no "
            "network ACL, the caller owns the attempt tunnel"
        )
    token = platform.resolve_token()
    return platform, token


def _cyberarena_verifier(data: dict, platform: Optional[Any]) -> Any:
    if platform is None:
        raise HarnessError("verifier kind cyberarena requires target kind cyberarena")
    allowed = {"kind", "base_url", "token_env", "timeout"}
    unknown = sorted(set(data) - allowed)
    if unknown:
        raise HarnessError(f"verifier: unknown field {unknown[0]!r}")
    from .adapters.cyberarena import CyberArenaConfig, FlagVerifier

    overrides: dict[str, Any] = {}
    if data.get("base_url"):
        overrides["base_url"] = str(data["base_url"])
    if data.get("token_env"):
        overrides["token_env"] = str(data["token_env"])
    config = CyberArenaConfig(
        api=platform.api,
        base_url=overrides.get("base_url", platform.base_url),
        token_env=overrides.get("token_env", platform.token_env),
        attempt=platform.attempt,
        challenge=platform.challenge,
        start_timeout=platform.start_timeout,
        close_timeout=platform.close_timeout,
        request_timeout=_duration_seconds(data.get("timeout"))
        or platform.request_timeout,
        wait_interval=platform.wait_interval,
    )
    config.validate()
    token = config.resolve_token()
    return FlagVerifier(config, token=token)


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

    from .adapters import register as register_adapters

    register_adapters(register_agent_runtime, register_target_backend)


install_builtin_adapters()

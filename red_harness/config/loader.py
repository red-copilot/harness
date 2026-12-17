"""Top-level run config schema, loader and kernel spec composition."""

from __future__ import annotations

import os
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any, Optional

import yaml

from ..core import HarnessError, IsolationMode, TargetSpec, Task
from ..intentest.retrieval import OfflineIntentGraph
from ..runtime import skills_materializer
from .agent import AgentFileSpec
from .bindings import _cyberarena_platform, _cyberarena_verifier
from .decode import _config_string_list, _reject_unknown
from .policy import BudgetFile, PolicyFile, ScopeFileConfig
from .registry import build_runtime, build_target
from .target import TargetFileConfig

LEGACY_KEYS = ("workflow", "pi", "agents", "targets", "exploration")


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
        from ..kernel.config import Spec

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
            from ..adapters.docker import (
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
                from ..adapters.verify import Command

                verifier = Command.from_dict(self.verifier)
                verifier_digest = verifier.binding_digest()
                known_secrets.extend(verifier.redaction_values())
        if platform_token:
            # Registering the value lets the redactor scrub it from journal
            # records, logs and verdict diagnostics without handing it to an
            # agent (``secret_env`` would do that).
            known_secrets.append(platform_token)

        intent_graph = load_intent_graph(self.intent_graph) if self.intent_graph else None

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


def load_intent_graph(path: str | Path) -> OfflineIntentGraph:
    """Load and validate an optional offline graph at the composition boundary."""
    try:
        data = yaml.safe_load(Path(path).read_text(encoding="utf-8"))
    except (OSError, yaml.YAMLError) as err:
        raise HarnessError(f"read intent graph {path!s}: {err}") from err
    if not isinstance(data, dict):
        raise HarnessError("intent graph must be a mapping")
    return OfflineIntentGraph.from_dict(data, source=str(path))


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
    from ..kernel.config import AgentSpec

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

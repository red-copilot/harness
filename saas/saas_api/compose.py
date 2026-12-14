"""Preset + request + target snapshot -> kernel Spec.

The composition root owns adapter wiring: ``load_config`` stays the one
strict decoder, and this module only injects the run-scoped inputs (task,
target, safe policy overrides and, for the scripted preset, the model-free
runtime factories).
"""

from __future__ import annotations

import copy
import json
import os
import tempfile
from pathlib import Path
from typing import Any

from red_harness.config import load_config
from red_harness.kernel.config import Spec

from .presets import Preset
from .scripted import ScriptedRuntime
from .settings import Settings

_OVERRIDE_POLICY = {
    "max_total_intents": ("policy", "max_total_intents"),
    "max_attempts_per_intent": ("policy", "max_attempts_per_intent"),
    "max_concurrent_attempts": ("policy", "max_concurrent_attempts"),
    "max_tool_calls_per_attempt": ("policy", "max_tool_calls_per_attempt"),
    "max_wall_time_per_attempt_seconds": ("policy", "max_wall_time_per_attempt"),
    "wall_time_seconds": ("budget", "wall_time_seconds"),
}


def _duration(value: float) -> str:
    return f"{value:g}s"


def compose_spec(
    *,
    preset: Preset,
    target: dict[str, Any],
    task_id: str,
    objective: str,
    accept_pattern: str,
    policy_overrides: dict[str, Any],
    settings: Settings,
    run_id: str,
) -> tuple[Spec, dict[str, Any]]:
    """Build a kernel ``Spec`` and the effective policy dict for display."""
    selected = {key: value for key, value in policy_overrides.items() if value is not None}
    for key in selected:
        if key not in preset.overrides:
            raise ValueError(f"policy override {key!r} is not allowed by the preset")
    effective = dict(preset.policy)
    effective.update(selected)

    raw = copy.deepcopy(preset.config)
    raw["task"] = {
        "id": task_id,
        "objective": objective,
    }
    if accept_pattern:
        raw["task"]["accept_pattern"] = accept_pattern
    target_cfg_conf = dict(raw.get("target") or {})
    target_cfg_conf.update(
        {
            "kind": "external",
            "id": target["id"],
            "addresses": list(target.get("addresses") or []),
            "isolation": "caller_managed",
        }
    )
    raw["target"] = target_cfg_conf
    policy_conf = dict(raw.get("policy") or {})
    budget_conf = dict(raw.get("budget") or {})
    for key, value in selected.items():
        section, field = _OVERRIDE_POLICY[key]
        if value is None:
            continue
        if section == "budget":
            budget_conf[field] = value
        elif key == "max_wall_time_per_attempt_seconds":
            policy_conf[field] = _duration(float(value))
        else:
            policy_conf[field] = value
    raw["policy"] = policy_conf
    raw["budget"] = budget_conf
    # The API owns the workspace root so every Run lands under one confined
    # service directory exactly like the CLI composition root.
    raw["workspace_root"] = str(settings.workspace_root)

    file_config = _decode_config(raw)
    starter = None
    owner = ""
    if preset.kind == "pi":
        from red_harness.adapters.docker import NewWithOwner, OwnerForDatabase

        owner = OwnerForDatabase(str(settings.db_path))
        starter = NewWithOwner(owner)
    spec = file_config.to_kernel_spec(starter, owner)

    if preset.kind == "scripted":
        from .scripted import loopback_address

        addresses = list(target.get("addresses") or [])
        if not addresses:
            raise ValueError("target has no addresses")
        host, port = loopback_address(addresses[0])
        address = f"{host}:{port}"
        spec.reasoner.runtime = ScriptedRuntime(
            "reasoner", str(settings.db_path), address
        )
        spec.executor.runtime = ScriptedRuntime(
            "executor", str(settings.db_path), address
        )
    elif preset.kind == "pi" and starter is not None:
        spec.reasoner.runtime = spec.reasoner.runtime.with_starter(starter) if hasattr(
            spec.reasoner.runtime, "with_starter"
        ) else spec.reasoner.runtime
        spec.executor.runtime = spec.executor.runtime.with_starter(starter) if hasattr(
            spec.executor.runtime, "with_starter"
        ) else spec.executor.runtime
    return spec, effective


def _decode_config(raw: dict[str, Any]) -> Any:
    """Decode a raw config dict through the real strict loader.

    ``load_config`` resolves sidecar paths relative to its file; presets have
    already made those paths absolute, so an ephemeral file in a private temp
    directory yields the exact same composition as the CLI.
    """
    fd, name = tempfile.mkstemp(prefix="saas-config-", suffix=".yaml")
    path = Path(name)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as handle:
            json_text = json.dumps(raw)
            # YAML is a superset of JSON, and JSON keeps the strict typing of
            # nested values intact through the loader.
            handle.write(json_text)
        return load_config(path)
    finally:
        try:
            path.unlink()
        except OSError:
            pass


def request_digest(payload: dict[str, Any]) -> str:
    """Stable digest used to reject idempotency-key reuse with a different body."""
    import hashlib

    encoded = json.dumps(payload, sort_keys=True, separators=(",", ":")).encode("utf-8")
    return hashlib.sha256(encoded).hexdigest()

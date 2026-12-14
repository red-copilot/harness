"""Server-authored presets: the only place execution configuration lives.

A preset wraps a standard ``harness/v4`` config file and adds the SaaS-facing
identity fields (id, name, description, runtime kind). Requests select a
preset by id; they never send image, command, mounts, network or env values.

Two preset kinds are supported:

``scripted``
    The model-free minimal closed loop. It runs a small local HTTP fixture and
    a scripted planner/executor through the real kernel, store, scope gate and
    verifier. No Docker and no model credentials are needed, which is what
    makes the local MVP runnable end to end.

``pi``
    The full Pi + Docker runtime. The preset's embedded config is decoded by
    the real ``load_config`` path; the runtime stays server-authored.
"""

from __future__ import annotations

import os
import re
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

import yaml


class PresetError(ValueError):
    """A preset is missing or malformed; fail closed at load time."""


_ID = re.compile(r"^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$")
_KINDS = ("scripted", "pi")


@dataclass(frozen=True)
class Preset:
    id: str
    name: str
    description: str
    kind: str
    config: dict[str, Any]
    secret_names: tuple[str, ...] = field(default_factory=tuple)
    policy: dict[str, Any] = field(default_factory=dict)
    overrides: tuple[str, ...] = field(default_factory=tuple)

    def public_dict(self) -> dict[str, Any]:
        """The API projection: no secret values, only names and safe policy."""
        return {
            "id": self.id,
            "name": self.name,
            "description": self.description,
            "kind": self.kind,
            "secret_names": list(self.secret_names),
            "policy": dict(self.policy),
            "overrides": list(self.overrides),
        }


def load_presets(directory: Path) -> dict[str, Preset]:
    """Load every ``*.yaml``/``*.yml`` preset in *directory* (non-recursive)."""
    if not directory.is_dir():
        return {}
    presets: dict[str, Preset] = {}
    for path in sorted(directory.iterdir()):
        if path.suffix.lower() not in (".yaml", ".yml") or not path.is_file():
            continue
        preset = load_preset(path)
        if preset.id in presets:
            raise PresetError(f"duplicate preset id {preset.id!r} in {path}")
        presets[preset.id] = preset
    return presets


def load_preset(path: Path) -> Preset:
    try:
        raw = yaml.safe_load(path.read_text(encoding="utf-8"))
    except (OSError, yaml.YAMLError) as err:
        raise PresetError(f"preset {path.name}: {err}") from err
    if not isinstance(raw, dict):
        raise PresetError(f"preset {path.name}: top level must be a mapping")
    allowed = {
        "id",
        "name",
        "description",
        "kind",
        "config",
        "secret_names",
        "policy",
        "overrides",
    }
    unknown = sorted(set(raw) - allowed)
    if unknown:
        raise PresetError(f"preset {path.name}: unknown field {unknown[0]!r}")
    preset_id = str(raw.get("id") or path.stem).strip()
    if not _ID.match(preset_id):
        raise PresetError(f"preset {path.name}: invalid id {preset_id!r}")
    kind = str(raw.get("kind") or "pi").strip().lower()
    if kind not in _KINDS:
        raise PresetError(f"preset {path.name}: unknown kind {kind!r}")
    config = raw.get("config")
    if not isinstance(config, dict):
        raise PresetError(f"preset {path.name}: config must be a mapping")
    config = dict(config)
    repo_root = Path(__file__).resolve().parents[2]
    for key in ("skills", "intent_graph"):
        value = config.get(key)
        if isinstance(value, str) and value and not os.path.isabs(value):
            config[key] = str((repo_root / value).resolve())
    verifier = config.get("verifier")
    if isinstance(verifier, dict) and isinstance(verifier.get("path"), str):
        verifier = dict(verifier)
        raw_path = verifier["path"]
        if raw_path and not os.path.isabs(raw_path):
            verifier["path"] = str((repo_root / raw_path).resolve())
        config["verifier"] = verifier
    secret_names = raw.get("secret_names") or []
    if not isinstance(secret_names, list) or any(
        not isinstance(item, str) or not item for item in secret_names
    ):
        raise PresetError(f"preset {path.name}: secret_names must be a list of strings")
    policy = raw.get("policy") or {}
    if not isinstance(policy, dict):
        raise PresetError(f"preset {path.name}: policy must be a mapping")
    overrides = raw.get("overrides") or []
    if not isinstance(overrides, list) or any(
        item
        not in (
            "max_total_intents",
            "max_attempts_per_intent",
            "max_concurrent_attempts",
            "max_tool_calls_per_attempt",
            "max_wall_time_per_attempt_seconds",
            "wall_time_seconds",
        )
        for item in overrides
    ):
        raise PresetError(f"preset {path.name}: overrides contains an unsafe field")
    return Preset(
        id=preset_id,
        name=str(raw.get("name") or preset_id),
        description=str(raw.get("description") or ""),
        kind=kind,
        config=config,
        secret_names=tuple(secret_names),
        policy=dict(policy),
        overrides=tuple(overrides),
    )

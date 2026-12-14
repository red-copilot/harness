"""Agent file spec: one decoded reasoner/executor block."""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any

from ..core import AgentDescriptor, HarnessError, Mount, ResourceSpec
from .decode import _reject_unknown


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

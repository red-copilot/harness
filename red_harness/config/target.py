"""Target file config: one decoded target block."""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Any

from ..core import HarnessError
from .decode import _reject_unknown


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

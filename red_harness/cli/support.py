"""Shared CLI constants, formatting helpers and small utilities."""

from __future__ import annotations

import json
from pathlib import Path
from typing import Any

VERSION = "0.1.0"
DEFAULT_DB = Path(".harness/harness.db")


def _print_json(value: Any) -> int:
    print(json.dumps(value, indent=2, default=str, sort_keys=True))
    return 0


def _iso(value) -> str:
    if value is None:
        return ""
    return value.strftime("%Y-%m-%dT%H:%M:%SZ")


USAGE = """Red Harness Python SDK
Usage:
  harness run --config run.yaml [--db path] [--json] [--resume run-id]
  harness drill --scenario id [--db path]
  harness runs list [--db path] [--limit n] [--json]
  harness runs show [--db path] --id run-id [--json [--verdict]]
  harness runs events [--db path] --id run-id [--after seq]
  harness runs logs [--db path] --id run-id [--tail n] [--after seq]
  harness runs board [--db path] --id run-id
  harness runs artifacts [--db path] --id run-id
  harness runs path [--db path] --id run-id [--format tree|mermaid|json]
  harness runs report [--db path] --id run-id [--format md|json]
  harness runs review [--db path] --id run-id
  harness runs review --batch index.json
  harness runs explain [--db path] --id run-id | --all [--json]
  harness runs cancel [--db path] --id run-id
  harness doctor [--db path]
  harness backup --db path --out path [--manifest path] [--workbench dir]
  harness version
The SDK enforces caller_managed target isolation; network ACLs are caller-owned."""


def _jsonable(value: Any) -> Any:
    from ..core import dataclass_dict

    return dataclass_dict(value)


def _now():
    from datetime import datetime, timezone

    return datetime.now(timezone.utc)

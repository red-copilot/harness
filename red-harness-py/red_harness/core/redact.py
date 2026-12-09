"""Secret-value redaction and evidence digests."""

from __future__ import annotations

import json
from typing import Any

from .constants import REDACTED_VALUE
from .errors import HarnessError
from .util import canonical_json, sha256_hex

__all__ = [
    "Redactor",
    "evidence_digest",
]


_SECRET_MARKERS = ("password=", "token=", "benchmark_token", "authorization: bearer")

# --- redaction ----------------------------------------------------------------
class Redactor:
    """Redacts registered secret values, never a value's shape.

    A recovered flag is the deliverable, so ``flag{...}`` is not a secret.
    """

    def __init__(self, *values: str) -> None:
        seen: set[str] = set()
        unique: list[str] = []
        for value in values:
            if not value or value in seen:
                continue
            seen.add(value)
            unique.append(value)
        unique.sort(key=len, reverse=True)
        self.values = unique

    def redact(self, value: str) -> str:
        for secret in self.values:
            value = value.replace(secret, REDACTED_VALUE)
        return value

    def contains(self, value: str) -> bool:
        if any(secret in value for secret in self.values):
            return True
        lowered = value.lower()
        return any(marker in lowered for marker in _SECRET_MARKERS)

    def redact_json(self, value: bytes) -> bytes:
        if not value:
            return value
        try:
            decoded = json.loads(value)
        except json.JSONDecodeError:
            return self.redact(value.decode("utf-8", "replace")).encode()
        return json.dumps(self._redact_value(decoded), separators=(",", ":"), ensure_ascii=False).encode()

    def _redact_value(self, value: Any) -> Any:
        if isinstance(value, str):
            return self.redact(value)
        if isinstance(value, list):
            return [self._redact_value(item) for item in value]
        if isinstance(value, dict):
            redacted: dict[str, Any] = {}
            for original in sorted(value):
                key = self.redact(str(original))
                candidate = key
                suffix = 2
                while candidate in redacted:
                    candidate = f"{key}#{suffix}"
                    suffix += 1
                redacted[candidate] = self._redact_value(value[original])
            return redacted
        return value

def evidence_digest(evidence: Any) -> str:
    if evidence in (None, b"", ""):
        return ""
    if isinstance(evidence, (bytes, bytearray)):
        try:
            value = json.loads(evidence)
        except json.JSONDecodeError as err:
            raise HarnessError("evidence is not valid JSON") from err
    else:
        value = evidence
    return sha256_hex(canonical_json(value))

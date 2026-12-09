"""First-wins command idempotency, ported from ``core/v6/idempotency.go``."""

from __future__ import annotations

import threading
from dataclasses import dataclass, field

from ..core import sha256_hex
from .errors import IdempotencyError, ValidationError
from .event import ValidChainHash
from .sealed import canonical_json


@dataclass
class CommandReceipt:
    project_id: str = ""
    event_seq: int = 0
    revision: int = 0


@dataclass
class CommandRecord:
    command_id: str = ""
    fingerprint: str = ""
    receipt: CommandReceipt = field(default_factory=CommandReceipt)

    def Validate(self) -> None:  # noqa: N802 - mirrors the Go method
        if _blank(self.command_id):
            raise ValidationError("command id is required")
        if not ValidChainHash(self.fingerprint):
            raise ValidationError(f"command fingerprint {self.fingerprint!r} is invalid")
        if _blank(self.receipt.project_id):
            raise ValidationError("command receipt project id is required")
        if self.receipt.event_seq == 0 or self.receipt.revision == 0:
            raise ValidationError("command receipt event_seq and revision are required")


def _blank(value: object) -> bool:
    return value is None or str(value).strip() == ""


class CommandIndex:
    """Concurrency-safe first-wins idempotency index."""

    def __init__(self) -> None:
        self._mu = threading.RLock()
        self._records: dict[str, CommandRecord] = {}

    def Observe(self, record: CommandRecord) -> tuple[CommandRecord, bool]:  # noqa: N802
        if _blank(record.command_id):
            raise IdempotencyError("command id is required")
        with self._mu:
            # Dedupe precedes validation: a replay returns the first result even
            # when later request fields would fail today's validation.
            existing = self._records.get(record.command_id)
            if existing is not None:
                return existing, True
            record.Validate()
            self._records[record.command_id] = record
            return record, False

    def Lookup(self, command_id: str) -> tuple[CommandRecord, bool]:  # noqa: N802
        with self._mu:
            record = self._records.get(command_id)
            return (record, True) if record is not None else (CommandRecord(), False)

    def Len(self) -> int:  # noqa: N802
        with self._mu:
            return len(self._records)


def CommandFingerprint(value: object) -> str:  # noqa: N802
    """Deterministic request fingerprint; duplicate ids still replay."""
    try:
        data = canonical_json(value)
    except (ValidationError, ValueError) as err:
        raise ValidationError(f"encode command fingerprint: {err}") from err
    return "sha256:" + sha256_hex(data)

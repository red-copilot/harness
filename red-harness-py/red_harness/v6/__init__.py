"""Red Harness v6 search-platform domain.

The package is deliberately independent of the v4/v5 Run model. It contains
pure domain values, lifecycle validation, sealed payloads and the per-project
event chain. Storage, transport, clocks and process I/O belong to adapters.

Ported from ``github.com/red-copilot/harness/core/v6``:

- ``types``       project, fact, intent, hint and reference values
- ``types_scope`` authorization envelope and target-address grammar
- ``event``       append-only event chain, hashing and verification
- ``state``       lifecycle transition validators
- ``idempotency`` first-wins command receipts
- ``sealed``      redaction, sealed text/JSON and canonical JSON
- ``projection``  replayable projection of an event chain
- ``errors``      typed fail-closed rejections
"""

from __future__ import annotations

__all__ = [
    "types",
    "types_scope",
    "event",
    "state",
    "idempotency",
    "sealed",
    "projection",
    "errors",
]

"""Secret redaction for persisted and model-visible data.

Python port of ``core/redactor.go`` and ``core/redact.go``.

The invariant is deliberate and must not be weakened: a :class:`Redactor`
removes the *values* it was given, never a value's shape. A recovered flag is
the deliverable a security Run exists to produce, so ``flag{...}`` is left
intact. ``contains`` still recognises credential-shaped assignments (the Go
behaviour), but ``redact`` never scrubs them by pattern.

The Sealed* wrappers mirror the Go types: text is redacted before it is hashed,
and a binary artifact that contains a registered secret is rejected rather than
archived.
"""

from __future__ import annotations

import copy
import json
from dataclasses import dataclass, field
from typing import Any, Optional

from .core import (
    REDACTED_VALUE,
    Artifact,
    Claim,
    HarnessError,
    Intent,
    IntentAttempt,
    Observation,
    Outcome,
    Usage,
    Verdict,
    canonical_json,
    validate_success_verdict,
)
from .journal import Record, RecordType, chain_hash, manifest_from_dict
from .journal.verdict import verdict_digest, verdict_snapshot

__all__ = [
    "REDACTED_VALUE",
    "Redactor",
    "ArtifactInput",
    "Batch",
    "Finalization",
    "LogRecord",
    "SealedArtifact",
    "SealedBatch",
    "SealedFinalization",
    "SealedLog",
    "SealedManifest",
    "contains_secret_like_value",
    "redact_artifact",
    "redact_claim",
    "redact_intent",
    "redact_intent_attempt",
    "redact_json_preserve",
    "redact_json_value",
    "redact_observation",
    "redact_result",
    "redact_run_result",
]

# Credential-shaped markers used by ``Contains``. These never drive redaction:
# a caller that holds an actual secret registers it explicitly.
_SECRET_MARKERS = (
    "password=",
    "token=",
    "benchmark_token",
    "authorization: bearer",
)

_HTML_ESCAPES = (
    ("<", "\\u003c"),
    (">", "\\u003e"),
    ("&", "\\u0026"),
    ("\u2028", "\\u2028"),
    ("\u2029", "\\u2029"),
)


def _reject_constant(value: str) -> Any:
    raise ValueError(f"invalid JSON constant {value!r}")


def _sanitize_surrogates(value: str) -> str:
    """Replace lone UTF-16 surrogates with U+FFFD, as Go's decoder does."""
    return "".join(
        "\ufffd" if "\ud800" <= char <= "\udfff" else char for char in value
    )


def _encode_json_string(value: str) -> str:
    text = json.dumps(_sanitize_surrogates(value), ensure_ascii=False)
    for old, new in _HTML_ESCAPES:
        text = text.replace(old, new)
    return text


def _format_float(value: float) -> str:
    """Format a float64 like Go ``strconv.AppendFloat`` in ``json.Marshal``."""
    if value != value or value in (float("inf"), float("-inf")):
        raise ValueError("unsupported float value")
    absolute = abs(value)
    text = repr(value)
    if absolute != 0 and (absolute < 1e-6 or absolute >= 1e21):
        mantissa, _, exponent = text.partition("e")
        if exponent:
            return f"{mantissa}e{int(exponent):+d}"
        return text
    if "e" in text or "E" in text:
        from decimal import Decimal

        text = format(Decimal(text), "f")
    if "." in text:
        text = text.rstrip("0").rstrip(".")
    return text


def _go_json_dumps(value: Any) -> str:
    """Encode like Go ``json.Marshal``: sorted keys, compact, HTML-escaped.

    Go leaves non-ASCII runes unescaped but escapes ``<``, ``>``, ``&`` and the
    line separators U+2028/U+2029. Numbers decode to float64 and are rendered
    with Go's shortest-round-trip formatting, so ``1`` and ``1.0`` both emit
    ``1``.
    """
    out: list[str] = []
    _write_json(value, out)
    return "".join(out)


def _write_json(value: Any, out: list[str]) -> None:
    if value is None:
        out.append("null")
    elif value is True:
        out.append("true")
    elif value is False:
        out.append("false")
    elif isinstance(value, str):
        out.append(_encode_json_string(value))
    elif isinstance(value, int):
        out.append(str(value))
    elif isinstance(value, float):
        out.append(_format_float(value))
    elif isinstance(value, list):
        out.append("[")
        for index, item in enumerate(value):
            if index:
                out.append(",")
            _write_json(item, out)
        out.append("]")
    elif isinstance(value, dict):
        out.append("{")
        for index, key in enumerate(sorted(value)):
            if index:
                out.append(",")
            out.append(_encode_json_string(str(key)))
            out.append(":")
            _write_json(value[key], out)
        out.append("}")
    else:
        raise TypeError(f"unsupported JSON value {type(value).__name__}")


def _redact_text(redactor: Optional["Redactor"], value: str) -> str:
    if redactor is None:
        return value
    return redactor.redact(value)


def contains_secret_like_value(value: str) -> bool:
    """Report a credential-shaped assignment, matching the Go helper.

    This is a detection heuristic, not a redaction rule.
    """
    lower = value.lower()
    return any(marker in lower for marker in _SECRET_MARKERS)


class Redactor:
    """Removes registered secret values from strings and JSON.

    Empty values are ignored, duplicates are collapsed, and values are applied
    longest-first so a secret that contains another secret is replaced whole.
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

    # -- scalar ------------------------------------------------------------

    def redact(self, value: str) -> str:
        for secret in self.values:
            value = value.replace(secret, REDACTED_VALUE)
        return value

    def contains(self, value: str | bytes) -> bool:
        if isinstance(value, (bytes, bytearray)):
            return self._contains_bytes(bytes(value))
        if any(secret in value for secret in self.values):
            return True
        return contains_secret_like_value(value)

    def _contains_bytes(self, data: bytes) -> bool:
        for secret in self.values:
            if secret.encode("utf-8") in data:
                return True
        return contains_secret_like_value(data.decode("utf-8", "replace"))

    def _redact_bytes(self, data: bytes) -> bytes:
        replacement = REDACTED_VALUE.encode("utf-8")
        for secret in self.values:
            data = data.replace(secret.encode("utf-8"), replacement)
        return data

    # -- JSON --------------------------------------------------------------

    def redact_json(self, value: bytes | bytearray | str) -> bytes:
        """Redact a JSON document preserving its structure.

        An empty document is returned unchanged. Invalid JSON, and any document
        that cannot be re-encoded, falls back to byte-wise replacement so no
        registered secret survives.
        """
        if isinstance(value, str):
            raw = value.encode("utf-8")
        else:
            raw = bytes(value)
        if not raw:
            return raw
        try:
            text = raw.decode("utf-8", "replace")
            decoded = json.loads(
                text, parse_constant=_reject_constant, parse_int=float
            )
        except (ValueError, UnicodeError):
            return self._redact_bytes(raw)
        try:
            encoded = _go_json_dumps(redact_json_value(self, decoded))
        except (TypeError, ValueError):
            return self._redact_bytes(raw)
        return encoded.encode("utf-8")

    # -- seals -------------------------------------------------------------

    def seal_manifest(self, manifest: Any) -> "SealedManifest":
        """Redact, decode and validate a manifest."""
        data = manifest.canonical_json()
        redacted = self.redact_json(data)
        try:
            decoded = json.loads(redacted.decode("utf-8"))
        except (ValueError, UnicodeError) as err:
            raise HarnessError("manifest became invalid after redaction") from err
        if not isinstance(decoded, dict):
            raise HarnessError("manifest became invalid after redaction")
        try:
            sealed = manifest_from_dict(decoded)
            sealed.validate()
        except (KeyError, TypeError, ValueError) as err:
            raise HarnessError(f"decode redacted manifest: {err}") from err
        return SealedManifest(sealed)

    def seal_batch(self, batch: "Batch") -> "SealedBatch":
        """Redact every payload and recompute the hash chain in order."""
        batch.validate()
        records = self._seal_records(batch.run_id, batch.records)
        state = batch.state
        if state is not None:
            state = copy.copy(state)
            state.error = self.redact(state.error)
        return SealedBatch(
            Batch(
                run_id=batch.run_id,
                expected_head=batch.expected_head,
                records=records,
                state=state,
                board_revision=batch.board_revision,
            )
        )

    def seal_finalization(self, finalization: "Finalization") -> "SealedFinalization":
        """Redact the error, verdict and records, then re-validate the shape."""
        finalization.validate()
        records = self._seal_records(finalization.run_id, finalization.records)
        verdict = self.redact_verdict(finalization.verdict)
        if verdict is not None and records[-1].type == RecordType.RUN_FINALIZED:
            record = records[-1]
            record.payload.update(
                verdict=verdict_snapshot(verdict),
                verdict_sha256=verdict_digest(verdict),
                verification_level=verdict.level,
                verdict_claims=json.loads(canonical_json(verdict.claims)),
            )
            record.hash = chain_hash(record.prev_hash, record)
        return SealedFinalization(
            Finalization(
                run_id=finalization.run_id,
                expected_head=finalization.expected_head,
                outcome=finalization.outcome,
                finished_at=finalization.finished_at,
                error=self.redact(finalization.error),
                usage=finalization.usage,
                verdict=verdict,
                records=records,
            )
        )

    def redact_verdict(self, verdict: Optional[Verdict]) -> Optional[Verdict]:
        if verdict is None:
            return None
        sealed = copy.deepcopy(verdict)
        sealed.message = self.redact(sealed.message)
        sealed.progress = self.redact(sealed.progress)
        for claim in sealed.claims:
            claim.claim_id = self.redact(claim.claim_id)
            claim.note = self.redact(claim.note)
        if sealed.evidence is not None:
            sealed.evidence = _redact_evidence(self, sealed.evidence)
        return sealed

    def seal_log(self, record: "LogRecord") -> "SealedLog":
        sealed = copy.copy(record)
        sealed.text = self.redact(record.text)
        return SealedLog(sealed)

    def seal_artifact(self, artifact: "ArtifactInput") -> "SealedArtifact":
        """Redact text content; reject binary content containing a secret."""
        if artifact.content is None:
            raise HarnessError("artifact content is required")
        try:
            data = _read_all(artifact.content)
        except (OSError, TypeError, ValueError) as err:
            raise HarnessError(f"read artifact content: {err}") from err
        try:
            text = data.decode("utf-8")
        except UnicodeDecodeError:
            if self._contains_bytes(data):
                raise HarnessError("binary artifact contains a known secret") from None
        else:
            cleaned = self.redact(text)
            if cleaned != text:
                data = cleaned.encode("utf-8")
        sealed = copy.copy(artifact)
        sealed.content = data
        sealed.size = len(data)
        return SealedArtifact(sealed)

    def _seal_records(self, run_id: str, records: list[Record]) -> list[Record]:
        out: list[Record] = []
        for i, record in enumerate(records):
            if record.run_id != run_id:
                raise HarnessError(
                    f"record {i} run_id {record.run_id!r} does not match {run_id!r}"
                )
            original = chain_hash(record.prev_hash, record)
            if original != record.hash:
                raise HarnessError(
                    f"record seq {record.seq} hash does not match its content"
                )
            redacted = self.redact_json(canonical_json(record.payload))
            try:
                payload = json.loads(redacted.decode("utf-8"))
            except (ValueError, UnicodeError) as err:
                raise HarnessError(
                    f"record seq {record.seq} payload became invalid after redaction"
                ) from err
            sealed = copy.copy(record)
            sealed.payload = payload
            if i > 0:
                sealed.prev_hash = out[i - 1].hash
            sealed.hash = chain_hash(sealed.prev_hash, sealed)
            out.append(sealed)
        return out


# --- JSON helpers -------------------------------------------------------------


def redact_json_value(redactor: Optional[Redactor], value: Any) -> Any:
    """Recursively redact strings, lists and object keys of decoded JSON."""
    if isinstance(value, str):
        return _redact_text(redactor, value)
    if isinstance(value, list):
        return [redact_json_value(redactor, item) for item in value]
    if isinstance(value, dict):
        redacted: dict[str, Any] = {}
        for original in sorted(value):
            key = _redact_text(redactor, str(original))
            candidate = key
            suffix = 2
            while candidate in redacted:
                candidate = f"{key}#{suffix}"
                suffix += 1
            redacted[candidate] = redact_json_value(redactor, value[original])
        return redacted
    return value


def redact_json_preserve(redactor: Optional[Redactor], value: bytes) -> bytes:
    """Module-level form of :meth:`Redactor.redact_json` (Go ``RedactJSON``)."""
    if redactor is None:
        redactor = Redactor()
    return redactor.redact_json(value)


def _redact_evidence(redactor: Optional[Redactor], evidence: Any) -> Any:
    """Redact verdict evidence, preserving the caller's representation."""
    if isinstance(evidence, (bytes, bytearray)):
        return redact_json_preserve(redactor, bytes(evidence))
    if isinstance(evidence, str):
        return redact_json_preserve(redactor, evidence.encode("utf-8")).decode("utf-8")
    data = redact_json_preserve(redactor, canonical_json(evidence))
    return json.loads(data.decode("utf-8"))


# --- structured helpers (core/redactor.go) ------------------------------------


def redact_observation(redactor: Optional[Redactor], observation: Observation) -> Observation:
    observation.id = _redact_text(redactor, observation.id)
    observation.run_id = _redact_text(redactor, observation.run_id)
    observation.intent_id = _redact_text(redactor, observation.intent_id)
    observation.attempt_id = _redact_text(redactor, observation.attempt_id)
    observation.kind = _redact_text(redactor, observation.kind)
    observation.summary = _redact_text(redactor, observation.summary)
    observation.target = _redact_text(redactor, observation.target)
    for i in range(len(observation.evidence)):
        observation.evidence[i] = redact_artifact(redactor, observation.evidence[i])
    return observation


def redact_artifact(redactor: Optional[Redactor], artifact: Artifact) -> Artifact:
    artifact.run_id = _redact_text(redactor, artifact.run_id)
    artifact.attempt_id = _redact_text(redactor, artifact.attempt_id)
    artifact.session_id = _redact_text(redactor, artifact.session_id)
    artifact.name = _redact_text(redactor, artifact.name)
    artifact.media_type = _redact_text(redactor, artifact.media_type)
    return artifact


def redact_claim(redactor: Optional[Redactor], claim: Claim) -> Claim:
    claim.id = _redact_text(redactor, claim.id)
    claim.run_id = _redact_text(redactor, claim.run_id)
    claim.task_id = _redact_text(redactor, claim.task_id)
    claim.description = _redact_text(redactor, claim.description)
    claim.source_intent_id = _redact_text(redactor, claim.source_intent_id)
    for i in range(len(claim.observation_ids)):
        claim.observation_ids[i] = _redact_text(redactor, claim.observation_ids[i])
    for i in range(len(claim.artifact_ids)):
        claim.artifact_ids[i] = _redact_text(redactor, claim.artifact_ids[i])
    return claim


def redact_intent(redactor: Optional[Redactor], intent: Intent) -> Intent:
    intent.id = _redact_text(redactor, intent.id)
    intent.run_id = _redact_text(redactor, intent.run_id)
    intent.description = _redact_text(redactor, intent.description)
    intent.executor_id = _redact_text(redactor, intent.executor_id)
    intent.result_claim_id = _redact_text(redactor, intent.result_claim_id)
    intent.error = _redact_text(redactor, intent.error)
    for i in range(len(intent.from_claim_ids)):
        intent.from_claim_ids[i] = _redact_text(redactor, intent.from_claim_ids[i])
    for i in range(len(intent.attempt_ids)):
        intent.attempt_ids[i] = _redact_text(redactor, intent.attempt_ids[i])
    return intent


def redact_intent_attempt(redactor: Optional[Redactor], attempt: IntentAttempt) -> IntentAttempt:
    attempt.id = _redact_text(redactor, attempt.id)
    attempt.run_id = _redact_text(redactor, attempt.run_id)
    attempt.intent_id = _redact_text(redactor, attempt.intent_id)
    attempt.session_id = _redact_text(redactor, attempt.session_id)
    attempt.conclusion = _redact_text(redactor, attempt.conclusion)
    attempt.error = _redact_text(redactor, attempt.error)
    return attempt


def redact_result(redactor: Optional[Redactor], result: Any) -> Any:
    """Redact a ``Result`` in place (Go ``RedactResult``)."""
    result.error = _redact_text(redactor, result.error)
    verdict = getattr(result, "verdict", None)
    if verdict is not None:
        verdict.message = _redact_text(redactor, verdict.message)
        if verdict.evidence is not None and len(verdict.evidence) > 0:
            verdict.evidence = _redact_evidence(redactor, verdict.evidence)
    for name in ("observations", "artifacts", "claims", "intents"):
        values = getattr(result, name, None)
        if not values:
            continue
        if name == "observations":
            for i in range(len(values)):
                values[i] = redact_observation(redactor, values[i])
        elif name == "artifacts":
            for i in range(len(values)):
                values[i] = redact_artifact(redactor, values[i])
        elif name == "claims":
            for i in range(len(values)):
                values[i] = redact_claim(redactor, values[i])
        else:
            for i in range(len(values)):
                values[i] = redact_intent(redactor, values[i])
    attempts = getattr(result, "intent_attempts", None)
    if attempts is None:
        attempts = getattr(result, "attempts", None)
    if attempts:
        for i in range(len(attempts)):
            attempts[i] = redact_intent_attempt(redactor, attempts[i])
    for session in getattr(result, "sessions", None) or []:
        if isinstance(session, dict):
            session["error"] = _redact_text(redactor, session.get("error", ""))
        else:
            session.error = _redact_text(redactor, session.error)
    return result


def redact_run_result(redactor: Optional[Redactor], result: Any) -> Any:
    """Return a deep-copied ``RunResult`` with model-authored text redacted.

    Code-assigned identifiers are preserved (unlike :func:`redact_result`), and
    the input, including board slices it aliases, is never mutated.
    """
    out = copy.deepcopy(result)
    out.error = _redact_text(redactor, getattr(out, "error", ""))
    verdict = getattr(out, "verdict", None)
    if verdict is not None:
        verdict.message = _redact_text(redactor, verdict.message)
        if verdict.evidence is not None and len(verdict.evidence) > 0:
            verdict.evidence = _redact_evidence(redactor, verdict.evidence)

    claims = getattr(out, "claims", None)
    if claims is not None:
        for claim in claims:
            claim.description = _redact_text(redactor, claim.description)
            if getattr(claim, "observation_ids", None) is not None:
                claim.observation_ids = list(claim.observation_ids)
            if getattr(claim, "artifact_ids", None) is not None:
                claim.artifact_ids = list(claim.artifact_ids)

    intents = getattr(out, "intents", None)
    if intents is not None:
        for intent in intents:
            intent.description = _redact_text(redactor, intent.description)
            intent.error = _redact_text(redactor, intent.error)
            if getattr(intent, "from_claim_ids", None) is not None:
                intent.from_claim_ids = list(intent.from_claim_ids)
            if getattr(intent, "attempt_ids", None) is not None:
                intent.attempt_ids = list(intent.attempt_ids)

    attempts = getattr(out, "attempts", None)
    if attempts is None:
        attempts = getattr(out, "intent_attempts", None)
    if attempts is not None:
        for attempt in attempts:
            attempt.conclusion = _redact_text(redactor, attempt.conclusion)
            attempt.error = _redact_text(redactor, attempt.error)

    observations = getattr(out, "observations", None)
    if observations is not None:
        for observation in observations:
            observation.summary = _redact_text(redactor, observation.summary)
            observation.target = _redact_text(redactor, observation.target)
            if getattr(observation, "evidence", None) is not None:
                for artifact in observation.evidence:
                    artifact.name = _redact_text(redactor, artifact.name)
                    artifact.media_type = _redact_text(redactor, artifact.media_type)
                observation.evidence = list(observation.evidence)

    artifacts = getattr(out, "artifacts", None)
    if artifacts is not None:
        for artifact in artifacts:
            artifact.name = _redact_text(redactor, artifact.name)
            artifact.media_type = _redact_text(redactor, artifact.media_type)
    return out


# --- sealing inputs and outputs (core/redact.go) ------------------------------


@dataclass
class ArtifactInput:
    """Port of Go ``ArtifactInput``. ``content`` may be bytes or a reader."""

    run_id: str = ""
    attempt_id: str = ""
    session_id: str = ""
    name: str = ""
    media_type: str = ""
    size: int = 0
    content: Any = None


@dataclass
class LogRecord:
    """Port of Go ``LogRecord``; only ``text`` is redacted."""

    seq: int = 0
    run_id: str = ""
    session_id: str = ""
    stream: str = ""
    time: Any = None
    text: str = ""


@dataclass
class Batch:
    """One atomic journal append (Go ``Batch``)."""

    run_id: str
    expected_head: int
    records: list[Record] = field(default_factory=list)
    state: Any = None
    board_revision: int = 0

    def validate(self) -> None:
        if not self.run_id:
            raise HarnessError("batch run_id is required")
        if not self.records:
            raise HarnessError("batch requires at least one record")
        for i, record in enumerate(self.records):
            if record.run_id != self.run_id:
                raise HarnessError(
                    f"batch record {i} run_id {record.run_id!r} does not match {self.run_id!r}"
                )
            want = self.expected_head + 1 + i
            if record.seq != want:
                raise HarnessError(f"batch record {i} seq {record.seq}, want {want}")
            if i > 0 and record.prev_hash != self.records[i - 1].hash:
                raise HarnessError(
                    f"batch record {i} prev_hash does not chain to record {i - 1}"
                )


@dataclass
class Finalization:
    """The atomic terminal write (Go ``Finalization``)."""

    run_id: str
    expected_head: int
    outcome: str
    finished_at: Any
    error: str = ""
    usage: Usage = field(default_factory=Usage)
    verdict: Optional[Verdict] = None
    records: list[Record] = field(default_factory=list)

    def validate(self) -> None:
        if not self.run_id:
            raise HarnessError("finalization run_id is required")
        if self.expected_head == 0:
            raise HarnessError("finalization expected_head is required")
        if not Outcome.valid(self.outcome):
            raise HarnessError(f"finalization outcome {self.outcome!r} is invalid")
        if self.finished_at is None:
            raise HarnessError("finalization finished_at is required")
        if not self.records:
            raise HarnessError("finalization requires final records")
        for i, record in enumerate(self.records):
            want = self.expected_head + 1 + i
            if record.seq != want:
                raise HarnessError(f"finalization record {i} seq {record.seq}, want {want}")
            if i > 0 and record.prev_hash != self.records[i - 1].hash:
                raise HarnessError(
                    f"finalization record {i} prev_hash does not chain to record {i - 1}"
                )
        last = self.records[-1]
        if self.outcome == Outcome.INTERRUPTED:
            if last.type != RecordType.RUN_INTERRUPTED:
                raise HarnessError("interrupted finalization must end with run.interrupted")
        elif last.type != RecordType.RUN_FINALIZED:
            raise HarnessError("finalization must end with run.finalized")
        if Outcome.success(self.outcome):
            validate_success_verdict(self.verdict)
        elif self.verdict is not None and self.verdict.success:
            raise HarnessError("a failed outcome cannot carry a successful verdict")


@dataclass
class SealedManifest:
    manifest: Any


@dataclass
class SealedBatch:
    batch: Batch


@dataclass
class SealedArtifact:
    artifact: ArtifactInput


@dataclass
class SealedLog:
    log: LogRecord


@dataclass
class SealedFinalization:
    finalization: Finalization


def _read_all(content: Any) -> bytes:
    if isinstance(content, (bytes, bytearray, memoryview)):
        return bytes(content)
    if isinstance(content, str):
        return content.encode("utf-8")
    reader = getattr(content, "read", None)
    if reader is None:
        raise HarnessError(f"artifact content {type(content).__name__} is not readable")
    data = reader()
    if isinstance(data, str):
        return data.encode("utf-8")
    if not isinstance(data, (bytes, bytearray, memoryview)):
        raise HarnessError("artifact content reader returned a non-byte value")
    return bytes(data)

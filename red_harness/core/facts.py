"""Facts, taint, artifacts and fact materialization."""

from __future__ import annotations

import math
from dataclasses import dataclass, field
from datetime import datetime
from typing import Optional, Sequence

from .constants import MAX_FACT_VALUE_BYTES
from .errors import FactProvenanceError, HarnessError
from .util import _blank

__all__ = [
    "Taint",
    "FactSource",
    "Fact",
    "FactProposal",
    "FactRejection",
    "Artifact",
    "validate_fact",
    "validate_fact_proposal",
    "materialize_facts_lenient",
    "materialize_facts",
]


# --- facts --------------------------------------------------------------------
class Taint:
    CLEAN = "clean"
    UNTRUSTED = "untrusted"

    @staticmethod
    def effective(value: str) -> str:
        return Taint.CLEAN if value == Taint.CLEAN else Taint.UNTRUSTED

    @staticmethod
    def valid(value: str) -> bool:
        return value in ("", Taint.CLEAN, Taint.UNTRUSTED)

class FactSource:
    OBSERVATION = "observation"

@dataclass
class Fact:
    kind: str
    subject: str
    predicate: str
    value: str
    source: str = ""
    confidence: float = 0.0
    taint: str = ""
    observation_id: str = ""
    artifact_ids: list[str] = field(default_factory=list)
    edge_source: str = ""
    edge_relation: str = ""
    edge_target: str = ""

@dataclass
class FactProposal:
    kind: str
    subject: str
    predicate: str
    value: str
    confidence: float = 0.0
    taint: str = ""
    evidence_files: list[str] = field(default_factory=list)
    edge_source: str = ""
    edge_relation: str = ""
    edge_target: str = ""

@dataclass
class FactRejection:
    observation: str
    index: int
    reason: str

@dataclass
class Artifact:
    id: str
    run_id: str = ""
    attempt_id: str = ""
    session_id: str = ""
    name: str = ""
    media_type: str = ""
    size: int = 0
    sha256: str = ""
    redacted: bool = False
    created_at: Optional[datetime] = None

def _validate_fact_fields(
    kind: str, subject: str, predicate: str, value: str, confidence: float, taint: str
) -> None:
    if _blank(kind) or _blank(subject) or _blank(predicate):
        raise HarnessError("fact requires kind, subject and predicate")
    if _blank(value):
        raise HarnessError("fact requires a value")
    if len(value) > MAX_FACT_VALUE_BYTES:
        raise HarnessError(f"fact value exceeds {MAX_FACT_VALUE_BYTES} characters")
    if not isinstance(confidence, (int, float)) or isinstance(confidence, bool):
        raise HarnessError("fact confidence must be a number")
    if not math.isfinite(confidence) or confidence < 0 or confidence > 1:
        raise HarnessError(f"fact confidence {confidence} is outside [0,1]")
    if not Taint.valid(taint):
        raise HarnessError(f"fact taint {taint!r} is unknown")

def _validate_fact_edge(source: str, relation: str, target: str) -> None:
    edge = (source, relation, target)
    if any(edge) and not all(not _blank(value) for value in edge):
        raise HarnessError("fact graph edge requires source, relation and target")

def validate_fact(fact: Fact) -> None:
    _validate_fact_fields(fact.kind, fact.subject, fact.predicate, fact.value, fact.confidence, fact.taint)
    _validate_fact_edge(fact.edge_source, fact.edge_relation, fact.edge_target)
    if fact.source != FactSource.OBSERVATION:
        raise FactProvenanceError(f"fact provenance is missing: fact source {fact.source!r} is not supported")
    if _blank(fact.observation_id):
        raise FactProvenanceError("fact provenance is missing: fact has no observation id")
    if not fact.artifact_ids:
        raise FactProvenanceError("fact provenance is missing: fact has no artifact ids")

def validate_fact_proposal(fact: FactProposal) -> None:
    _validate_fact_fields(fact.kind, fact.subject, fact.predicate, fact.value, fact.confidence, fact.taint)
    _validate_fact_edge(fact.edge_source, fact.edge_relation, fact.edge_target)
    if not fact.evidence_files:
        raise FactProvenanceError("fact provenance is missing: fact has no evidence files")

def materialize_facts_lenient(
    proposals: Sequence[FactProposal],
    observation: str,
    observation_id: str,
    files: Sequence[str],
    artifacts: Sequence[Artifact],
) -> tuple[list[Fact], list[FactRejection]]:
    if not proposals:
        return [], []
    if _blank(observation_id):
        raise FactProvenanceError("fact provenance is missing: observation id is required")
    if len(files) != len(artifacts):
        raise FactProvenanceError(
            f"fact provenance is missing: {len(files)} files archived as {len(artifacts)} artifacts"
        )
    ids_by_file: dict[str, list[str]] = {}
    for file_name, artifact in zip(files, artifacts, strict=True):
        clean = file_name.removeprefix("./")
        ids_by_file.setdefault(clean, []).append(artifact.id)
    accepted: list[Fact] = []
    rejected: list[FactRejection] = []
    for index, proposal in enumerate(proposals):
        try:
            validate_fact_proposal(proposal)
        except HarnessError as err:
            rejected.append(FactRejection(observation, index, str(err)))
            continue
        ids: list[str] = []
        missing = ""
        for file_name in proposal.evidence_files:
            clean = file_name.removeprefix("./")
            matched = ids_by_file.get(clean)
            if matched is None:
                missing = file_name
                break
            ids.extend(matched)
        if missing:
            rejected.append(
                FactRejection(
                    observation,
                    index,
                    f"cites {missing!r} which is not evidence of this observation",
                )
            )
            continue
        if not ids:
            rejected.append(FactRejection(observation, index, "cites no archived artifact"))
            continue
        accepted.append(
            Fact(
                kind=proposal.kind,
                subject=proposal.subject,
                predicate=proposal.predicate,
                value=proposal.value,
                confidence=proposal.confidence,
                taint=Taint.effective(proposal.taint),
                source=FactSource.OBSERVATION,
                observation_id=observation_id,
                artifact_ids=ids,
                edge_source=proposal.edge_source,
                edge_relation=proposal.edge_relation,
                edge_target=proposal.edge_target,
            )
        )
    return accepted, rejected

def materialize_facts(
    proposals: Sequence[FactProposal],
    observation_id: str,
    files: Sequence[str],
    artifacts: Sequence[Artifact],
) -> list[Fact]:
    facts, rejected = materialize_facts_lenient(proposals, observation_id, observation_id, files, artifacts)
    if rejected:
        first = rejected[0]
        raise FactProvenanceError(f"fact provenance is missing: fact {first.index} {first.reason}")
    return facts

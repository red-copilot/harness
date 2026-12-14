"""Read-only verification of single runs and offline batch records."""

from __future__ import annotations

import hashlib
import json
import os
import re
import sqlite3
from collections import Counter
from pathlib import Path
from typing import Any

from .core import HarnessError, Outcome, VerdictAuthority, VerificationLevel
from .journal import Board, RecordType
from .store import NotFound, V5Store


def review_run(db: Path, run_id: str, *, task_id: str | None = None) -> dict[str, Any]:
    """Check a consistent SQLite snapshot and expose no artifact contents."""
    result: dict[str, Any] = {"run_id": run_id, "issues": []}
    issues = result["issues"]
    try:
        with V5Store.open_reader(db, snapshot=True) as store:
            state = store.state(run_id)
            result.update(phase=state.phase, outcome=state.outcome, head_hash=state.head_hash,
                          head_seq=state.head_seq)
            manifest = store.manifest(run_id)
            result.update(task_id=manifest.task.id, manifest_digest=manifest.digest())
            if task_id is not None and manifest.task.id != task_id:
                issues.append("task_mismatch")
            store.verify_chain(run_id)
            result["chain"] = "verified"
            audit = store.final_verdict(run_id)
            result.update(finalization=audit.finalization, verdict_digest=audit.digest)
            if audit.finalization != "verified":
                issues.append("nonterminal" if audit.finalization == "nonterminal" else "invalid_finalization")
            if audit.digest in ("invalid", "legacy_unverifiable"):
                issues.append(audit.digest + "_verdict")
            if audit.verdict is not None:
                result.update(authority=audit.verdict.authority,
                              verification_level=VerificationLevel.name(audit.verdict.level))
            _review_events(store, run_id, result)
            restored = store.replay(run_id)
            result["replay"] = "verified"
            _review_proof(store, restored.board, result)
    except NotFound:
        issues.append("run_missing")
    except (HarnessError, sqlite3.Error, OSError, ValueError, TypeError):
        issues.append("replay_failed" if result.get("chain") == "verified" else "journal_unreadable")
    return result


def _review_events(store: V5Store, run_id: str, result: dict[str, Any]) -> None:
    records = store.events(run_id)
    counts = Counter(record.type for record in records)
    started = counts[RecordType.VERIFIER_STARTED]
    completed = counts[RecordType.VERIFIER_COMPLETED]
    result.update(verifier_started=started, verifier_completed=completed)
    if completed > started:
        legacy = "verdict" not in records[-1].payload
        result["issues"].append("legacy_verifier_events" if legacy else "unpaired_verifier_events")
    elif started > completed:
        result["issues"].append("verifier_completion_missing")


def _review_proof(store: V5Store, board: Board, result: dict[str, Any]) -> None:
    result["goals_met"] = board.goals_met()
    artifacts = board.proven_artifacts()
    result["proof_artifacts"] = len(artifacts)
    issues = result["issues"]
    if result.get("authority") == VerdictAuthority.GRAPH and result["outcome"] == Outcome.SUCCEEDED:
        if not result["goals_met"] or not artifacts:
            issues.append("graph_proof_missing")
    failures = 0
    for artifact in artifacts:
        try:
            with store.open_artifact(artifact.sha256) as stream:
                size = 0
                digest = hashlib.sha256()
                for block in iter(lambda: stream.read(65536), b""):
                    size += len(block)
                    digest.update(block)
            if digest.hexdigest() != artifact.sha256 or size != artifact.size:
                failures += 1
        except (HarnessError, OSError):
            failures += 1
    result["proof_artifacts_failed"] = failures
    if failures:
        issues.append("proof_artifact_invalid")


def _fields(value: Any, required: set[str], optional: set[str], label: str) -> dict[str, Any]:
    if not isinstance(value, dict) or not required <= value.keys() or value.keys() - required - optional:
        raise ValueError(f"invalid {label} fields")
    return value


def _identifier(value: Any) -> str:
    if not isinstance(value, str) or not re.fullmatch(r"[A-Za-z0-9_.:-]{1,160}", value):
        raise ValueError("invalid review identifier")
    return value


def _list(value: Any) -> list[Any]:
    if not isinstance(value, list):
        raise ValueError("expected a list in the batch index")
    return value


def _count(value: Any) -> int:
    if type(value) is not int or value < 0:
        raise ValueError("invalid count in the batch index")
    return value


def review_batch(index: Path) -> dict[str, Any]:
    """Review explicit runs and cumulative observations in source order."""
    batch = _fields(json.loads(index.read_text(encoding="utf-8")), {"version", "challenges"}, set(), "batch")
    if type(batch["version"]) is not int or batch["version"] != 1:
        raise ValueError("unsupported batch index version")
    tasks = set()
    runs = set()
    receipts = set()
    reviews = []
    for raw in _list(batch["challenges"]):
        task = _fields(raw, {"task_id", "total", "runs", "receipts"}, set(), "challenge")
        task_id = _identifier(task["task_id"])
        total = _count(task["total"])
        if task_id in tasks or not total:
            raise ValueError("duplicate task or zero total in the batch index")
        tasks.add(task_id)
        task_reviews = []
        for raw_run in _list(task["runs"]):
            run = _fields(raw_run, {"db", "run_id"}, {"output_run_id"}, "run reference")
            run_id = _identifier(run["run_id"])
            if run_id in runs or not isinstance(run["db"], str) or not run["db"].strip():
                raise ValueError("duplicate run or invalid database reference")
            if os.path.isabs(run["db"]):
                raise ValueError("database reference must be relative to the index")
            base = index.parent.resolve()
            target = (base / run["db"]).resolve()
            if not target.is_relative_to(base):
                raise ValueError("database reference escapes the index directory")
            runs.add(run_id)
            review = review_run(target, run_id, task_id=task_id)
            if "output_run_id" in run and _identifier(run["output_run_id"]) != run_id:
                review["issues"].append("output_run_mismatch")
            task_reviews.append(review)
        observations, accepted, availability = _review_receipts(task["receipts"], task_reviews, total, receipts)
        status = ("unknown" if accepted is None else "complete" if accepted == total else
                  "partial" if accepted else "incomplete")
        reviews.append(dict(task_id=task_id, total=total, accepted=accepted, status=status,
                            availability=availability, runs=task_reviews, receipts=observations,
                            issues=[] if task_reviews else ["no_run_reference"]))
    return {"challenges": reviews, "counts": dict(Counter(task["status"] for task in reviews))}


def _review_receipts(
    entries: Any, reviews: list[dict[str, Any]], total: int, seen: set[str],
) -> tuple[list[dict[str, Any]], int | None, str]:
    by_id = {review["run_id"]: review for review in reviews}
    results = []
    accepted = None
    availability = "unknown"
    for raw in _list(entries):
        row = _fields(raw, {"receipt_id", "availability"}, {"accepted", "run_id", "head_hash"}, "receipt")
        receipt_id = _identifier(row["receipt_id"])
        if receipt_id in seen:
            raise ValueError("duplicate receipt identifier")
        seen.add(receipt_id)
        availability = row["availability"]
        result = {"receipt_id": receipt_id, "availability": availability, "binding": "task_only"}
        if availability not in ("known", "unavailable", "expired"):
            raise ValueError("invalid receipt availability")
        if "run_id" in row or "head_hash" in row:
            if availability != "known":
                raise ValueError("only observed progress can have a Run binding")
            result["binding"] = _receipt_binding(row, by_id)
        if availability == "known":
            observed = _count(row.get("accepted"))
            if observed > total:
                raise ValueError("receipt progress exceeds the task total")
            result["accepted"] = observed
            if result["binding"] == "mismatch":
                result["issue"] = "receipt_run_mismatch"
            elif accepted is not None and observed < accepted:
                result["issue"] = "progress_regression"
            else:
                accepted = observed
        elif "accepted" in row:
            raise ValueError("unavailable progress cannot carry a count")
        results.append(result)
    return results, accepted, availability


def _receipt_binding(row: dict[str, Any], reviews: dict[str, dict[str, Any]]) -> str:
    run_id = _identifier(row.get("run_id"))
    head = row.get("head_hash")
    if not isinstance(head, str) or not re.fullmatch(r"[a-f0-9]{64}", head):
        raise ValueError("invalid receipt head hash")
    review = reviews.get(run_id, {})
    if (
        review.get("head_hash") == head
        and review.get("outcome") == Outcome.SUCCEEDED
        and review.get("chain") == review.get("replay") == review.get("finalization") == "verified"
        and review.get("verdict_digest") == "verified"
        and "task_mismatch" not in review["issues"]
    ):
        return "run"
    return "mismatch"

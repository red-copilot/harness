"""Read/audit ``runs`` subcommands and operator cancellation."""

from __future__ import annotations

import json
import sys

from ..core import HarnessError
from ..store import NotFound, V5Store
from .support import DEFAULT_DB, _iso, _jsonable, _now, _print_json


def _summary(run: dict, store: V5Store) -> dict:
    run_id = run["run_id"]
    board = store.board(run_id)
    summary = {
        "run_id": run_id,
        "phase": run["phase"],
        "outcome": run["outcome"],
        "task_id": run.get("task_id", ""),
        "target_id": run.get("target_id", ""),
        "error": run.get("error", ""),
        "created_at": _iso(run.get("created_at")),
        "started_at": _iso(run.get("started_at")),
        "finished_at": _iso(run.get("finished_at")),
        "claims": len(board.claims),
        "intents": len(board.intents),
        "attempts": len(board.attempts),
        "artifacts": len(board.artifacts),
    }
    return {key: value for key, value in summary.items() if value not in ("", 0, None) or key in ("run_id", "phase", "created_at")}


def runs_list(args) -> int:
    with V5Store.open_reader(args.db) as store:
        runs = store.list_runs(args.limit)
        if args.json:
            return _print_json([_summary(run, store) for run in runs])
        for run in runs:
            print(f"{run['run_id']} {run['phase']:<11} {run['outcome']:<11} {_iso(run['created_at'])}")
        return 0


def runs_show(args) -> int:
    if args.verdict and not args.json:
        raise HarnessError("--verdict requires --json")
    with V5Store.open_reader(args.db) as store:
        run = _require_run(store, args.id)
        summary = _summary(run, store)
        if args.verdict:
            verdict = store.verdict(args.id)
            summary["verdict"] = None if verdict is None else _jsonable(verdict)
        if args.json:
            return _print_json(summary)
        print(f"run       {summary['run_id']}")
        print(f"phase     {summary['phase']} {summary.get('outcome', '')}")
        print(f"task      {summary.get('task_id', '')}")
        print(f"target    {summary.get('target_id', '')}")
        print(f"created   {summary['created_at']}")
        if summary.get("started_at"):
            print(f"started   {summary['started_at']}")
        if summary.get("finished_at"):
            print(f"finished  {summary['finished_at']}")
        if summary.get("error"):
            print(f"error     {summary['error']}")
        print(
            f"board     claims={summary.get('claims', 0)} intents={summary.get('intents', 0)} "
            f"attempts={summary.get('attempts', 0)} artifacts={summary.get('artifacts', 0)}"
        )
        return 0


def runs_events(args) -> int:
    with V5Store.open_reader(args.db) as store:
        _require_run(store, args.id)
        for record in store.events(args.id, args.after):
            print(json.dumps(_jsonable(record), default=str, sort_keys=True))
        return 0


def runs_logs(args) -> int:
    with V5Store.open_reader(args.db) as store:
        _require_run(store, args.id)
        logs = store.logs(args.id, args.after)
        if args.tail > 0 and len(logs) > args.tail:
            logs = logs[-args.tail :]
        for record in logs:
            print(f"{_iso(record['time'])} {record['session_id']} {record['text']}")
        return 0


def runs_board(args) -> int:
    with V5Store.open_reader(args.db) as store:
        _require_run(store, args.id)
        board = store.board(args.id)
        return _print_json(
            {
                "run_id": args.id,
                "revision": board.revision,
                "claims": [_jsonable(claim) for claim in board.claims],
                "intents": [_jsonable(intent) for intent in board.intents],
                "attempts": [_jsonable(attempt) for attempt in board.attempts],
                "observations": [_jsonable(observation) for observation in board.observations],
                "nodes": [_jsonable(node) for node in board.nodes],
                "edges": [_jsonable(edge) for edge in board.edges],
            }
        )


def runs_artifacts(args) -> int:
    with V5Store.open_reader(args.db) as store:
        _require_run(store, args.id)
        artifacts = sorted(store.artifacts(args.id), key=lambda item: item.name)
        return _print_json([_jsonable(artifact) for artifact in artifacts])


def runs_review(args) -> int:
    from ..review import review_batch, review_run

    if args.batch is not None:
        if args.db is not None:
            raise HarnessError("--db requires --id")
        batch = review_batch(args.batch)
        _print_json(batch)
        return 1 if _review_batch_unreadable(batch) else 0
    result = review_run(args.db or DEFAULT_DB, args.id)
    _print_json(result)
    return 0 if result.get("chain") == "verified" else 1


def _review_batch_unreadable(batch: dict) -> bool:
    fatal = {"journal_unreadable", "replay_failed"}
    return any(
        fatal.intersection(run.get("issues", []))
        for challenge in batch.get("challenges", [])
        for run in challenge.get("runs", [])
    )


def runs_report(args) -> int:
    from ..report import RunRecord, build_input, json_bytes, markdown

    if args.format not in ("md", "markdown", "json"):
        raise HarnessError(f"unknown format {args.format!r}; use md or json")
    with V5Store.open_reader(args.db) as store:
        state = store.state(args.id)
        manifest = store.manifest(args.id)
        board = store.board(args.id)
        records = store.events(args.id, 0)
        verdict = store.verdict(args.id)
        try:
            store.verify_chain(args.id)
            chain_ok = True
        except HarnessError:
            chain_ok = False
    run = RunRecord(
        id=args.id,
        phase=state.phase,
        outcome=state.outcome,
        error=state.error,
        spec=manifest.canonical_dict(),
        created_at=manifest.created_at,
    )
    inp = build_input(run, board, records, verdict, state, manifest, chain_ok)
    if args.format == "json":
        sys.stdout.write(json_bytes(inp).decode("utf-8") + "\n")
    else:
        sys.stdout.write(markdown(inp).decode("utf-8"))
    return 0


def runs_path(args) -> int:
    from ..pathview import build_path, render_json, render_mermaid, render_tree

    if args.format not in ("tree", "mermaid", "json"):
        raise HarnessError(f"unknown format {args.format!r}; use tree, mermaid or json")
    with V5Store.open_reader(args.db) as store:
        try:
            # The state row is the existence check; scanning the whole run
            # table just to answer "does this id exist" is quadratic on a
            # populated database.
            state = store.state(args.id)
        except NotFound:
            raise HarnessError(f"run {args.id!r} not found") from None
        board = store.board(args.id)
        verdict = store.verdict(args.id)
    view = build_path(board, verdict, state.outcome)
    if args.format == "json":
        sys.stdout.write(render_json(view))
    elif args.format == "mermaid":
        sys.stdout.write(render_mermaid(view))
    else:
        sys.stdout.write(render_tree(view))
    return 0


def runs_explain(args) -> int:
    from ..explain import explain, summarize

    with V5Store.open_reader(args.db) as store:
        if args.id:
            runs = [args.id]
        elif args.all:
            runs = [row["run_id"] for row in store.list_runs(args.limit)]
        else:
            raise HarnessError("run id is required (or --all)")
        explanations = [explain(run_id, store.events(run_id, 0)) for run_id in runs]
    if args.json:
        if args.all:
            return _print_json(
                {
                    "runs": [item.to_dict() for item in explanations],
                    "aggregate": summarize(explanations),
                }
            )
        return _print_json(explanations[0].to_dict())
    if args.all:
        for cls, count in summarize(explanations):
            print(f"{cls:<32} {count}")
        return 0
    item = explanations[0]
    print(f"run     {item.run_id}")
    print(f"outcome {item.outcome}")
    print(f"class   {item.cls}")
    print(f"why     {item.why}")
    if item.evidence:
        print("ev      " + " · ".join(f"seq {seq}" for seq in item.evidence))
    print(f"next    {item.next}")
    return 0


def runs_cancel(args) -> int:
    # Cancellation finalizes only a Run it can prove has no live owner. The
    # process lease is the proof, so this refuses while a writer holds it.
    with V5Store.open_writer(args.db) as store:
        state = store.state(args.id)
        from ..core import Outcome, Phase

        if state.phase == Phase.TERMINAL:
            print(f"{args.id} already terminal ({state.outcome})")
            return 0
        # A live owner holds the exclusive flock; open_writer would have failed.
        store.finalize(
            _records_for_cancel(store, args.id, state),
            outcome=Outcome.CANCELLED,
            expected_head=state.head_seq,
            verdict=None,
            finished_at=_now(),
            error="cancelled by operator",
            usage=state.usage,
        )
        print(f"{args.id} cancelled")
        return 0


def _require_run(store: V5Store, run_id: str) -> dict:
    for run in store.list_runs(100000):
        if run["run_id"] == run_id:
            return run
    raise HarnessError(f"run {run_id!r} not found")


def _records_for_cancel(store: V5Store, run_id: str, state):
    """One terminal run.finalized record for an operator cancellation."""
    from ..journal import RecordType, new_record

    at = _now()
    return [
        new_record(
            run_id,
            state.head_seq + 1,
            RecordType.RUN_FINALIZED,
            at,
            {
                "outcome": "cancelled",
                "error": "cancelled by operator",
                "at": at,
            },
            state.head_hash,
        )
    ]

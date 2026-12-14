"""The ``harness`` command-line surface.

Port of ``internal/cli`` plus ``cmd/harness``. Commands that need execution
adapters (``run``) are composed from the same registries as the Go binary; a
missing adapter fails closed with a clear message instead of starting a Run
that cannot execute.
"""

from __future__ import annotations

import argparse
import json
import sqlite3
import sys
from pathlib import Path
from typing import Any, Optional

from ..core import HarnessError
from ..store import NotFound, V5Store

VERSION = "0.1.0"
DEFAULT_DB = Path(".harness/harness.db")


def _print_json(value: Any) -> int:
    print(json.dumps(value, indent=2, default=str, sort_keys=True))
    return 0


def _iso(value) -> str:
    if value is None:
        return ""
    return value.strftime("%Y-%m-%dT%H:%M:%SZ")


# --- runs ---------------------------------------------------------------------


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


# --- doctor / backup / version ------------------------------------------------


def doctor(args) -> int:
    if not Path(args.db).exists():
        raise HarnessError(f"database does not exist: {args.db}")
    with V5Store.open_writer(args.db) as store:
        for run in store.list_runs(100000):
            store.verify_chain(run["run_id"])
        version = store.schema_version()
    return _print_json(
        {
            "status": "ok",
            "database": str(args.db),
            "schema": f"v{version}",
            "isolation": "caller_managed",
        }
    )


def backup(args) -> int:
    from ..backup import add_workbench_backup, create_backup

    if not args.out:
        raise HarnessError("--out is required")
    manifest_path = args.manifest or (str(args.out) + ".json")
    manifest = create_backup(str(args.db), str(args.out), manifest_path)
    sidecar = args.workbench
    if not sidecar:
        sidecar = str(Path(args.db).parent / "workbench")
    manifest = add_workbench_backup(manifest_path, sidecar, str(args.out) + ".workbench")
    return _print_json(manifest.to_dict())


def version(_args) -> int:
    print(VERSION)
    return 0


def help_command(_args) -> int:
    print(USAGE)
    return 0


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
  harness runs review [--db path] --id run-id
  harness runs review --batch index.json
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


# --- argument parsing ---------------------------------------------------------


def _build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="harness", add_help=False)
    commands = parser.add_subparsers(dest="command")

    def db_arg(sub):
        sub.add_argument("--db", type=Path, default=DEFAULT_DB)

    run = commands.add_parser("run")
    run.add_argument("--config")
    run.add_argument("--file")
    db_arg(run)
    run.add_argument("--json", action="store_true")
    run.add_argument("--resume")

    runs = commands.add_parser("runs")
    run_commands = runs.add_subparsers(dest="runs_command", required=True)

    listing = run_commands.add_parser("list")
    db_arg(listing)
    listing.add_argument("--limit", type=int, default=50)
    listing.add_argument("--json", action="store_true")

    show = run_commands.add_parser("show")
    db_arg(show)
    show.add_argument("--id", required=True)
    show.add_argument("--json", action="store_true")
    show.add_argument("--verdict", action="store_true")

    events = run_commands.add_parser("events")
    db_arg(events)
    events.add_argument("--id", required=True)
    events.add_argument("--after", type=int, default=0)

    logs = run_commands.add_parser("logs")
    db_arg(logs)
    logs.add_argument("--id", required=True)
    logs.add_argument("--after", type=int, default=0)
    logs.add_argument("--tail", type=int, default=0)

    board = run_commands.add_parser("board")
    db_arg(board)
    board.add_argument("--id", required=True)

    artifacts = run_commands.add_parser("artifacts")
    db_arg(artifacts)
    artifacts.add_argument("--id", required=True)

    path_cmd = run_commands.add_parser("path")
    db_arg(path_cmd)
    path_cmd.add_argument("--id", required=True)
    path_cmd.add_argument("--format", default="tree")

    review = run_commands.add_parser("review", help="audit saved Runs and offline receipts")
    review.add_argument("--db", type=Path)
    review_source = review.add_mutually_exclusive_group(required=True)
    review_source.add_argument("--id")
    review_source.add_argument("--batch", type=Path)

    report = run_commands.add_parser("report")
    db_arg(report)
    report.add_argument("--id", required=True)
    report.add_argument("--format", default="md")

    explain = run_commands.add_parser("explain")
    db_arg(explain)
    explain.add_argument("--id")
    explain.add_argument("--all", action="store_true")
    explain.add_argument("--limit", type=int, default=100)
    explain.add_argument("--json", action="store_true")

    cancel = run_commands.add_parser("cancel")
    db_arg(cancel)
    cancel.add_argument("--id", required=True)

    doctor_cmd = commands.add_parser("doctor")
    db_arg(doctor_cmd)

    backup_cmd = commands.add_parser("backup")
    db_arg(backup_cmd)
    backup_cmd.add_argument("--out", required=True)
    backup_cmd.add_argument("--manifest")
    backup_cmd.add_argument("--workbench")

    commands.add_parser("version")
    commands.add_parser("help")
    return parser


def main(argv: Optional[list[str]] = None) -> int:
    args_list = list(sys.argv[1:] if argv is None else argv)
    try:
        from ..env import load_env_file

        load_env_file(".env")
    except HarnessError as err:
        print(f"error: {err}", file=sys.stderr)
        return 1
    if not args_list:
        print(USAGE)
        return 0
    if args_list[0] in ("--version", "-v"):
        return version(None)
    if args_list[0] in ("--help", "-h"):
        print(USAGE)
        return 0
    parser = _build_parser()
    try:
        args = parser.parse_args(args_list)
        if args.command == "runs":
            return {
                "list": runs_list,
                "show": runs_show,
                "events": runs_events,
                "logs": runs_logs,
                "board": runs_board,
                "artifacts": runs_artifacts,
                "path": runs_path,
                "report": runs_report,
                "review": runs_review,
                "explain": runs_explain,
                "cancel": runs_cancel,
            }[args.runs_command](args)
        if args.command == "doctor":
            return doctor(args)
        if args.command == "backup":
            return backup(args)
        if args.command == "version":
            return version(args)
        if args.command == "help":
            return help_command(args)
        if args.command == "run":
            return run_command(args)
        parser.print_usage(sys.stderr)
        return 2
    except (OSError, ValueError, sqlite3.Error, HarnessError) as err:
        print(f"error: {err}", file=sys.stderr)
        return 1


def run_command(args) -> int:
    """Start or resume one Run.

    Composition lives here exactly as in the Go binary: the config loader
    produces a kernel Spec, and registered adapters supply the workspace,
    runtime and target backends. Any missing piece fails closed.
    """
    from ..config import load_config

    config_path = args.config or args.file
    if not config_path:
        raise HarnessError("config path is required")
    cfg = load_config(config_path)

    from ..adapters.net import SystemResolver
    from ..kernel.config import Config as KernelConfig
    from ..kernel.runner import Runner, run_session_count
    from ..runtime import CryptoIDs, OSSecrets, OSWorkspace, SystemClock
    from ..store import V5Store

    owner = _database_owner(args.db)
    starter = _docker_starter(owner)
    spec = cfg.to_kernel_spec(starter, owner)
    spec.validate()

    with V5Store.open_writer(args.db) as store:
        if starter is not None and hasattr(starter, "cleanup_orphans"):
            try:
                starter.cleanup_orphans()
            except Exception as err:  # noqa: BLE001 - orphan cleanup is best effort
                raise HarnessError(f"cleanup orphans: {err}") from err
        runner = Runner.new(
            KernelConfig(
                store=store,
                clock=SystemClock(),
                ids=CryptoIDs(),
                secrets=OSSecrets(),
                workspace=OSWorkspace(),
                workspace_root=cfg.workspace_root or ".harness/workspaces",
                max_sessions=run_session_count(spec.policy),
                close_timeout=30.0,
                finalize_timeout=30.0,
                # Holding the writer lock proves no other process is driving
                # this database, so a non-terminal Run in it is an orphan left
                # by a killed process rather than live work. Without this, a
                # batch that kills the harness never writes a terminal record
                # and the Run stays "running" forever.
                recovery_guard=_abandoned_run_guard(args.resume or ""),
                # I9: scope-pinned names need a resolver at the network edge.
                # The kernel receives addresses, never a socket.
                resolver=SystemResolver(),
            )
        )
        try:
            if args.resume:
                result = runner.resume(args.resume, spec).wait()
            else:
                result = runner.run(spec)
        finally:
            runner.close()

    if args.json:
        return _print_json(_jsonable(result))
    verdict = getattr(result, "verdict", None)
    score = verdict.score if verdict is not None else 0.0
    print(f"{result.run_id} {result.phase}/{result.outcome} score={score:.0f}")
    return 1 if getattr(result, "error", "") else 0


def _abandoned_run_guard(resume_id: str):
    """Interrupt Runs that no live process owns, except the one being resumed.

    The writer lock is already held when this guard runs, so every non-terminal
    Run in the database is by definition abandoned: either a previous process
    was killed mid-Run, or this invocation is about to resume it. The resume
    target is the only Run that must stay non-terminal for that second reason.
    """

    def guard(state) -> bool:
        return state.run_id != resume_id

    return guard


def _database_owner(db_path) -> str:
    try:
        from ..adapters.docker import OwnerForDatabase
    except (ImportError, AttributeError):
        return ""
    return OwnerForDatabase(str(db_path))


def _docker_starter(owner: str):
    try:
        from ..adapters.docker import NewWithOwner
    except (ImportError, AttributeError):
        return None
    return NewWithOwner(owner)


def _jsonable(value: Any) -> Any:
    from ..core import dataclass_dict

    return dataclass_dict(value)


def _now():
    from datetime import datetime, timezone

    return datetime.now(timezone.utc)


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


if __name__ == "__main__":
    raise SystemExit(main())

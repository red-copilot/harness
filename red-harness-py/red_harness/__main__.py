"""Command-line entry point for offline defensive drills and the journal store."""

import argparse
from datetime import datetime, timezone
import json
from pathlib import Path
import sqlite3
import sys

from .core import HarnessError
from .drill import record_drill, show_drill


DEFAULT_DB = Path(".harness/drill-python.db")
DEFAULT_JOURNAL_DB = Path(".harness/harness-python.db")


def _status(argv: list[str] | None) -> int:
    from .core import AgentDescriptor, TargetSpec, Task, VerifierDescriptor, default_run_policy
    from .journal import Manifest, RecordType, new_record
    from .store import V5Store

    parser = argparse.ArgumentParser(prog="red_harness journal", description="inspect a v5 journal database")
    sub = parser.add_subparsers(dest="command", required=True)
    status = sub.add_parser("status", help="replay and print a Run's state and board summary")
    status.add_argument("--db", type=Path, default=DEFAULT_JOURNAL_DB)
    status.add_argument("--id", required=True)
    init = sub.add_parser("init", help="create a fresh Run manifest with a run.created record")
    init.add_argument("--db", type=Path, default=DEFAULT_JOURNAL_DB)
    init.add_argument("--id", required=True)
    init.add_argument("--objective", required=True)

    args = parser.parse_args(argv)
    try:
        if args.command == "status":
            with V5Store.open_reader(args.db) as store:
                restored = store.replay(args.id)
                return _print({
                    "run_id": args.id,
                    "phase": restored.state.phase,
                    "outcome": restored.state.outcome,
                    "head_seq": restored.head_seq,
                    "board_revision": restored.board.revision,
                    "claims": len(restored.board.claims),
                    "intents": len(restored.board.intents),
                    "goals_met": restored.board.goals_met(),
                })
        # init
        now = datetime.now(timezone.utc)
        manifest = Manifest(
            schema_version=5,
            run_id=args.id,
            task=Task(id="task", objective=args.objective),
            target=TargetSpec(id="target", isolation="caller_managed"),
            policy=default_run_policy(),
            reasoner=AgentDescriptor(id="reasoner"),
            executor=AgentDescriptor(id="executor"),
            verifier=VerifierDescriptor(id="verifier"),
            created_at=now,
        )
        digest = manifest.digest()
        record = new_record(
            args.id,
            1,
            RecordType.RUN_CREATED,
            now,
            {
                "task_id": "task",
                "target_id": "target",
                "manifest_digest": digest,
                "reasoner_id": "reasoner",
                "executor_id": "executor",
            },
            digest,
        )
        with V5Store.open_writer(args.db) as store:
            state = store.create(manifest, [record])
        return _print({"run_id": args.id, "phase": state.phase, "head_seq": state.head_seq})
    except (OSError, ValueError, sqlite3.Error, HarnessError) as err:
        print(f"{parser.prog}: {err}", file=sys.stderr)
        return 1


def _print(value) -> int:
    print(json.dumps(value, default=str))
    return 0


def main(argv: list[str] | None = None) -> int:
    args_list = list(sys.argv[1:] if argv is None else argv)

    # Offline drill and journal helpers keep their own narrow parsers.
    if args_list and args_list[0] == "journal":
        return _status(args_list[1:])
    if args_list and args_list[0] == "drill":
        parser = argparse.ArgumentParser(prog="harness drill")
        parser.add_argument("--scenario", required=True)
        parser.add_argument("--db", type=Path, default=DEFAULT_DB)
        args = parser.parse_args(args_list[1:])
        try:
            result = record_drill(args.db, args.scenario)
        except (OSError, ValueError, sqlite3.Error, HarnessError) as err:
            print(f"{parser.prog}: {err}", file=sys.stderr)
            return 1
        print(json.dumps(result))
        return 0

    # The drill archive predates the journal CLI and stores its own rows. Keep
    # `runs show` working against a drill database; the journal projection owns
    # every other database.
    if args_list[:2] == ["runs", "show"]:
        parser = argparse.ArgumentParser(prog="harness runs show")
        parser.add_argument("--id", required=True)
        parser.add_argument("--db", type=Path, default=DEFAULT_DB)
        args = parser.parse_args(args_list[2:])
        if _has_drill_table(args.db):
            try:
                result = show_drill(args.db, args.id)
            except (OSError, ValueError, sqlite3.Error, HarnessError) as err:
                print(f"harness runs show: {err}", file=sys.stderr)
                return 1
            print(json.dumps(result))
            return 0

    from .cli.main import main as cli_main

    return cli_main(args_list)


def _has_drill_table(path: Path) -> bool:
    if not Path(path).exists():
        return False
    try:
        with sqlite3.connect(str(path)) as conn:
            row = conn.execute(
                "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='drill_runs'"
            ).fetchone()
        return bool(row and row[0])
    except sqlite3.Error:
        return False


if __name__ == "__main__":
    raise SystemExit(main())

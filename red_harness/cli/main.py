"""The ``harness`` command-line surface.

Port of ``internal/cli`` plus ``cmd/harness``. Commands that need execution
adapters (``run``) are composed from the same registries as the Go binary; a
missing adapter fails closed with a clear message instead of starting a Run
that cannot execute.

The aggregate modules are ``support`` (shared constants/formatting), ``parser``
(argument surface), ``runs`` (read/audit subcommands) and ``admin``
(doctor/backup/version/help); this module owns the dispatcher and the ``run``
composition root.
"""

from __future__ import annotations

import sqlite3
import sys
from typing import Optional

from ..core import HarnessError
from .admin import backup, doctor, help_command, version
from .parser import _build_parser
from .runs import (
    runs_artifacts,
    runs_board,
    runs_cancel,
    runs_events,
    runs_explain,
    runs_list,
    runs_logs,
    runs_path,
    runs_report,
    runs_review,
    runs_show,
)
from .support import USAGE, _jsonable, _print_json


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


if __name__ == "__main__":
    raise SystemExit(main())

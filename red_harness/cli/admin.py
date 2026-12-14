"""Maintenance and informational CLI commands."""

from __future__ import annotations

from pathlib import Path

from ..core import HarnessError
from ..store import V5Store
from .support import USAGE, VERSION, _print_json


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

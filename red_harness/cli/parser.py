"""Argument parser for the ``harness`` command-line surface."""

from __future__ import annotations

import argparse
from pathlib import Path

from .support import DEFAULT_DB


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

"""Tests for objective-artefact harvesting.

The live-bench failure this covers: a Run configured ``stop_signal_file:
proof.txt`` had the flag on disk in every executor workspace, the attempt loop
stopped on it, and the verifier still reported "no flag-shaped string in
archived evidence" because nothing ever archived that file. ``accept_pattern``
was empty, and harvest returned 0 before touching any workspace.
"""

from __future__ import annotations

import os
import shutil
import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from red_harness.core import (
    Artifact,
    ClaimKind,
    HarnessError,
)
from red_harness.journal import RecordType
from red_harness.kernel.harvest import first_match, harvest_objective, unique
from red_harness.runtime import OSWorkspace

AT = datetime(2026, 12, 13, 12, 0, 0, tzinfo=timezone.utc)


class _Store:
    """Minimal artifact-store port: content-addressed, in memory."""

    def __init__(self) -> None:
        self.blobs: dict[str, bytes] = {}
        self.claims: list[dict[str, Any]] = []
        self.entries: list[Any] = []

    def put(self, artifact_input) -> Artifact:
        import hashlib

        content = artifact_input.content
        if hasattr(content, "read"):
            content = content.read()
        data = bytes(content)
        sha = hashlib.sha256(data).hexdigest()
        self.blobs[sha] = data
        artifact = Artifact(
            id=sha,
            run_id=artifact_input.run_id,
            attempt_id=artifact_input.attempt_id,
            session_id=artifact_input.session_id,
            name=artifact_input.name,
            media_type=artifact_input.media_type,
            size=len(data),
            sha256=sha,
            redacted=False,
        )
        # ``archive_evidence`` re-reads the sealed input's content when the
        # store round-trips it; the real port keeps it on the record.
        artifact.content = data
        return artifact


class _Redactor:
    def redact(self, text: str) -> str:
        return text

    def contains(self, data: bytes) -> bool:
        return False

    def seal_artifact(self, artifact_input) -> Any:
        data = artifact_input.content
        if hasattr(data, "read"):
            data = data.read()
        data = bytes(data)

        class _Sealed:
            pass

        sealed = _Sealed()
        sealed.content = data
        sealed.artifact = Artifact(
            id="",
            run_id=artifact_input.run_id,
            attempt_id=artifact_input.attempt_id,
            session_id=artifact_input.session_id,
            name=artifact_input.name,
            media_type=artifact_input.media_type,
            size=len(data),
            sha256="",
            redacted=False,
        )
        sealed.artifact.content = data
        return sealed


class _Attempt:
    def __init__(self, attempt_id: str, intent_id: str, session_id: str) -> None:
        self.id = attempt_id
        self.intent_id = intent_id
        self.session_id = session_id


class _Board:
    def __init__(self, attempts: list[_Attempt]) -> None:
        self.attempts = attempts


class _Writer:
    def __init__(self, board: _Board, store: _Store) -> None:
        self.redactor = _Redactor()
        self._board = board
        self._store = store
        self.appended: list[Any] = []

    def board_snapshot(self) -> _Board:
        return self._board

    def entity(self, kind: str) -> str:
        return f"{kind}:1"

    def append(self, at, *entries) -> None:
        self.appended.extend(entries)
        for entry in entries:
            if entry.type == RecordType.CLAIM_CREATED:
                self._store.claims.append(entry.payload["claim"])


class _Dirs:
    def __init__(self, root: str) -> None:
        self._root = root

    def root(self) -> str:
        return self._root

    def session_dir(self, session_id: str) -> str:
        path = os.path.join(self._root, session_id)
        os.makedirs(path, mode=0o700, exist_ok=True)
        return path


class _Task:
    def __init__(self, accept_pattern: str = "") -> None:
        self.id = "task-1"
        self.accept_pattern = accept_pattern


class _Manifest:
    def __init__(self, accept_pattern: str = "") -> None:
        self.task = _Task(accept_pattern)


class _Exploration:
    def __init__(self, stop_signal_file: str = "") -> None:
        self.stop_signal_file = stop_signal_file


class _Evidence:
    max_evidence_files_per_attempt = 8
    max_artifact_bytes = 1024 * 1024
    max_attempt_artifact_bytes = 4 * 1024 * 1024


class _Policy:
    def __init__(self, stop_signal_file: str = "") -> None:
        self.exploration = _Exploration(stop_signal_file)
        self.evidence = _Evidence()


class _Target:
    target_id = "target-1"


class _Runner:
    def __init__(self, store: _Store, workspace: OSWorkspace) -> None:
        self.store = store
        self.workspace = workspace


class _Controller:
    """The narrow controller surface harvest_objective actually uses."""

    def __init__(
        self,
        root: str,
        *,
        accept_pattern: str = "",
        stop_signal_file: str = "",
    ) -> None:
        self.id = "run-1"
        self.dirs = _Dirs(root)
        self.session_ids = ["planner", "executor-1"]
        self.target = _Target()
        self.manifest = _Manifest(accept_pattern)
        self.policy = _Policy(stop_signal_file)
        self.store = _Store()
        self.runner = _Runner(self.store, OSWorkspace())
        self._clock = 0
        self.writer = _Writer(
            _Board([_Attempt("attempt:1", "intent:1", "executor-1")]), self.store
        )

    def now(self) -> datetime:
        self._clock += 1
        return AT


class HarvestSignalFileTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = self.tmp.name

    def _controller(self, **kwargs) -> _Controller:
        controller = _Controller(self.root, **kwargs)
        executor = controller.dirs.session_dir("executor-1")
        Path(executor, "proof.txt").write_text(
            "flag{9f2ac664-6fce-4226-84a8-410a89b18c3b}\n", encoding="utf-8"
        )
        return controller

    def test_stop_signal_file_is_harvested_without_accept_pattern(self) -> None:
        controller = self._controller(stop_signal_file="proof.txt")
        found = harvest_objective(controller)
        self.assertEqual(found, 1)
        self.assertEqual(len(controller.store.claims), 1)
        claim = controller.store.claims[0]
        self.assertEqual(claim["kind"], ClaimKind.FINDING)
        self.assertIn("proof.txt", claim["description"])
        self.assertIn("stop_signal_file", claim["description"])
        # The artefact was archived, so a verifier can see the flag.
        self.assertTrue(
            any(b"flag{" in blob for blob in controller.store.blobs.values())
        )

    def test_empty_signal_file_is_not_a_finding(self) -> None:
        controller = self._controller(stop_signal_file="proof.txt")
        path = os.path.join(controller.dirs.session_dir("executor-1"), "proof.txt")
        Path(path).write_text("   \n", encoding="utf-8")
        self.assertEqual(harvest_objective(controller), 0)
        self.assertEqual(controller.store.claims, [])

    def test_no_signal_and_no_pattern_does_nothing(self) -> None:
        controller = self._controller()
        self.assertEqual(harvest_objective(controller), 0)
        self.assertEqual(controller.store.claims, [])

    def test_accept_pattern_still_works(self) -> None:
        controller = self._controller(accept_pattern=r"flag\{[^}]+\}")
        found = harvest_objective(controller)
        self.assertEqual(found, 1)
        self.assertIn("pattern flag", controller.store.claims[0]["description"])

    def test_signal_file_outside_the_root_is_not_read(self) -> None:
        # ``../escape.txt`` from executor-1 lands in the run root, not the
        # temp directory's parent. The file has to sit where the join resolves.
        controller = self._controller(stop_signal_file="../escape.txt")
        escaped = Path(self.root) / "escape.txt"
        escaped.write_text("flag{escape}\n", encoding="utf-8")
        self.assertEqual(harvest_objective(controller), 0)
        self.assertEqual(controller.store.claims, [])

    def test_absolute_signal_path_is_not_read(self) -> None:
        outside = Path(self.root).parent / "absolute-proof.txt"
        outside.write_text("flag{absolute}\n", encoding="utf-8")
        self.addCleanup(lambda: outside.unlink(missing_ok=True))
        controller = self._controller(stop_signal_file=str(outside))
        self.assertEqual(harvest_objective(controller), 0)
        self.assertEqual(controller.store.claims, [])

    def test_session_root_symlink_is_rejected(self) -> None:
        controller = self._controller(accept_pattern=r"flag\{[^}]+\}")
        session = Path(controller.dirs.session_dir("executor-1"))
        shutil.rmtree(session)
        external = Path(self.root) / "external"
        external.mkdir()
        (external / "proof.txt").write_text("flag{external}", encoding="utf-8")
        session.symlink_to(external, target_is_directory=True)

        with self.assertRaises(HarnessError):
            harvest_objective(controller)
        self.assertEqual(controller.store.claims, [])

    def test_pattern_scan_skips_hardlinked_files(self) -> None:
        controller = self._controller(accept_pattern=r"flag\{[^}]+\}")
        session = Path(controller.dirs.session_dir("executor-1"))
        (session / "proof.txt").unlink()
        outside = Path(self.root) / "outside.txt"
        outside.write_text("flag{external-link}", encoding="utf-8")
        os.link(outside, session / "linked.txt")

        self.assertEqual(harvest_objective(controller), 0)
        self.assertEqual(controller.store.claims, [])

    def test_signal_symlink_that_leaves_the_session_is_not_read(self) -> None:
        controller = self._controller(stop_signal_file="proof.txt")
        outside = Path(self.root) / "secret.txt"
        outside.write_text("flag{via-symlink}\n", encoding="utf-8")
        link = Path(controller.dirs.session_dir("executor-1")) / "proof.txt"
        link.unlink()
        link.symlink_to(outside)
        self.assertEqual(harvest_objective(controller), 0)
        self.assertEqual(controller.store.claims, [])

    def test_harvest_does_not_follow_or_replace_output_symlink(self) -> None:
        controller = self._controller(stop_signal_file="proof.txt")
        session = Path(controller.dirs.session_dir("executor-1"))
        outside = Path(self.root) / "outside.txt"
        outside.write_text("keep me", encoding="utf-8")
        harvest_dir = session / "harvest"
        harvest_dir.mkdir()
        (harvest_dir / "objective.txt").symlink_to(outside)

        with self.assertRaises(HarnessError):
            harvest_objective(controller)
        self.assertEqual(outside.read_text(encoding="utf-8"), "keep me")
        self.assertEqual(controller.store.claims, [])

    def test_harvest_does_not_replace_output_hardlink(self) -> None:
        controller = self._controller(stop_signal_file="proof.txt")
        session = Path(controller.dirs.session_dir("executor-1"))
        outside = Path(self.root) / "outside.txt"
        outside.write_text("keep me", encoding="utf-8")
        harvest_dir = session / "harvest"
        harvest_dir.mkdir()
        os.link(outside, harvest_dir / "objective.txt")

        with self.assertRaises(HarnessError):
            harvest_objective(controller)
        self.assertEqual(outside.read_text(encoding="utf-8"), "keep me")
        self.assertEqual(controller.store.claims, [])

    def test_signal_symlink_inside_the_session_is_the_agents_file(self) -> None:
        controller = self._controller(stop_signal_file="proof.txt")
        session = Path(controller.dirs.session_dir("executor-1"))
        target = session / "notes.txt"
        target.write_text("flag{inside-link}\n", encoding="utf-8")
        link = session / "proof.txt"
        link.unlink()
        link.symlink_to(target.name)
        found = harvest_objective(controller)
        self.assertEqual(found, 1)
        self.assertTrue(
            any(b"flag{inside-link}" in blob for blob in controller.store.blobs.values())
        )


class HarvestHelperTests(unittest.TestCase):
    def test_unique_preserves_order(self) -> None:
        self.assertEqual(unique(["a", "b", "a"]), ["a", "b"])

    def test_first_match_shortens(self) -> None:
        self.assertEqual(first_match([]), "")
        self.assertEqual(first_match(["short"]), "short")
        self.assertTrue(first_match(["x" * 40]).endswith("..."))


if __name__ == "__main__":
    unittest.main()

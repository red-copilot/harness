"""Backup/create/verify tests (port of store/sqlite/backup_test.go semantics)."""

import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path

from red_harness.backup import (
    add_workbench_backup,
    create_backup,
    verify_backup_manifest,
)
from red_harness.core import (
    AgentDescriptor,
    HarnessError,
    TargetSpec,
    Task,
    VerifierDescriptor,
    default_run_policy,
)
from red_harness.journal import Manifest, RecordType, new_record
from red_harness.store import V5Store


def make_store(path: Path) -> None:
    now = datetime.now(timezone.utc)
    manifest = Manifest(
        schema_version=5,
        run_id="run-1",
        task=Task(id="task-1", objective="prove it"),
        target=TargetSpec(id="target-1", isolation="caller_managed"),
        policy=default_run_policy(),
        reasoner=AgentDescriptor(id="reasoner"),
        executor=AgentDescriptor(id="executor"),
        verifier=VerifierDescriptor(id="verifier"),
        created_at=now,
    )
    record = new_record(
        "run-1",
        1,
        RecordType.RUN_CREATED,
        now,
        {
            "task_id": "task-1",
            "target_id": "target-1",
            "manifest_digest": manifest.digest(),
            "reasoner_id": "reasoner",
            "executor_id": "executor",
        },
        manifest.digest(),
    )
    with V5Store.open_writer(path) as store:
        store.create(manifest, [record])


class BackupTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)
        self.db = self.dir / "harness.db"
        make_store(self.db)

    def test_create_and_verify(self):
        backup = self.dir / "backup.db"
        manifest_path = self.dir / "backup.json"
        manifest = create_backup(str(self.db), str(backup), str(manifest_path))
        self.assertTrue(backup.exists())
        self.assertEqual(manifest.row_counts["run_manifests"], 1)
        self.assertEqual(manifest.schema_version, 6)
        verified = verify_backup_manifest(str(manifest_path))
        self.assertEqual(verified.sha256, manifest.sha256)

    def test_refuses_to_overwrite(self):
        backup = self.dir / "backup.db"
        backup.write_bytes(b"existing")
        with self.assertRaises(HarnessError):
            create_backup(str(self.db), str(backup), str(self.dir / "m.json"))

    def test_refuses_same_path(self):
        with self.assertRaises(HarnessError):
            create_backup(str(self.db), str(self.db), str(self.dir / "m.json"))

    def test_refuses_path_aliases_and_preserves_source(self):
        source_alias = self.dir / "source-alias.db"
        source_alias.symlink_to(self.db)
        with self.assertRaises(HarnessError):
            create_backup(
                str(self.db), str(self.dir / "backup.db"), str(source_alias)
            )
        self.assertTrue(self.db.exists())

        backup_alias = self.dir / "backup-alias.db"
        backup_alias.symlink_to(self.db)
        with self.assertRaises(HarnessError):
            create_backup(str(self.db), str(backup_alias), str(self.dir / "m.json"))
        self.assertTrue(self.db.exists())

    def test_refuses_manifest_alias_to_backup_and_existing_manifest(self):
        backup = self.dir / "backup.db"
        manifest_alias = self.dir / "manifest-alias.db"
        manifest_alias.symlink_to(backup)
        with self.assertRaises(HarnessError):
            create_backup(str(self.db), str(backup), str(manifest_alias))
        self.assertFalse(backup.exists())

        manifest_path = self.dir / "m.json"
        manifest_path.write_text("preserve", encoding="utf-8")
        with self.assertRaises(HarnessError):
            create_backup(str(self.db), str(backup), str(manifest_path))
        self.assertEqual(manifest_path.read_text(encoding="utf-8"), "preserve")
        self.assertFalse(backup.exists())

    def test_refuses_backup_path_hard_link_to_source(self):
        backup = self.dir / "backup.db"
        backup.hardlink_to(self.db)
        with self.assertRaises(HarnessError):
            create_backup(str(self.db), str(backup), str(self.dir / "m.json"))
        self.assertTrue(self.db.exists())

    def test_tampered_backup_detected(self):
        backup = self.dir / "backup.db"
        manifest_path = self.dir / "backup.json"
        create_backup(str(self.db), str(backup), str(manifest_path))
        data = backup.read_bytes()
        backup.write_bytes(data[:-10] + b"0123456789")
        with self.assertRaises(HarnessError):
            verify_backup_manifest(str(manifest_path))

    def test_workbench_sidecar_round_trip(self):
        backup = self.dir / "backup.db"
        manifest_path = self.dir / "backup.json"
        create_backup(str(self.db), str(backup), str(manifest_path))
        workbench = self.dir / "workbench"
        workbench.mkdir()
        (workbench / "presets.yaml").write_text("a: 1\n", encoding="utf-8")
        manifest = add_workbench_backup(
            str(manifest_path), str(workbench), str(self.dir / "workbench-backup")
        )
        self.assertEqual(manifest.workbench.file_count, 1)
        verify_backup_manifest(str(manifest_path))

    def test_workbench_destination_inside_source_rejected(self):
        with self.assertRaises(HarnessError):
            add_workbench_backup(
                str(self.dir / "missing.json"), str(self.dir), str(self.dir / "inside")
            )
        # Missing manifest is the first failure; create one and retry.
        backup = self.dir / "backup.db"
        manifest_path = self.dir / "backup.json"
        create_backup(str(self.db), str(backup), str(manifest_path))
        with self.assertRaises(HarnessError):
            add_workbench_backup(str(manifest_path), str(self.dir), str(self.dir / "inside"))


if __name__ == "__main__":
    unittest.main()

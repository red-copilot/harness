"""Skill-pack materialization: what reaches a Run's ``/skills`` mount."""

from __future__ import annotations

import os
import tempfile
import unittest
from pathlib import Path

from red_harness.core import HarnessError
from red_harness.runtime import OSWorkspace, copy_skill_pack, skills_materializer


class SkillPackTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.dir = Path(self.tmp.name)
        self.source = self.dir / "skills"
        self.dest = self.dir / "run" / "skills"

    def skill(self, name: str, body: str = "body\n") -> Path:
        directory = self.source / name
        directory.mkdir(parents=True)
        (directory / "SKILL.md").write_text(body, encoding="utf-8")
        return directory

    def test_copies_each_skill_directory(self):
        self.skill("submit-flag")
        self.skill("probe", body="probe\n")
        (self.source / "submit-flag" / "submit_flag.py").write_text("print(1)\n")

        copy_skill_pack(str(self.source), str(self.dest))

        self.assertTrue((self.dest / "submit-flag" / "SKILL.md").is_file())
        self.assertTrue((self.dest / "submit-flag" / "submit_flag.py").is_file())
        self.assertTrue((self.dest / "probe" / "SKILL.md").is_file())

    def test_copies_only_directories_holding_a_skill_file(self):
        # A stray file beside the skills is configuration, not agent input.
        self.skill("submit-flag")
        (self.source / "notes.txt").write_text("private\n", encoding="utf-8")
        (self.source / "not-a-skill").mkdir()
        (self.source / "not-a-skill" / "data.txt").write_text("private\n")

        copy_skill_pack(str(self.source), str(self.dest))

        self.assertFalse((self.dest / "notes.txt").exists())
        self.assertFalse((self.dest / "not-a-skill").exists())

    def test_refuses_a_symlink_without_writing_anything(self):
        directory = self.skill("submit-flag")
        outside = self.dir / "outside.txt"
        outside.write_text("host secret\n", encoding="utf-8")
        os.symlink(outside, directory / "leak")

        with self.assertRaises(HarnessError) as ctx:
            copy_skill_pack(str(self.source), str(self.dest))

        self.assertIn("symlink", str(ctx.exception))
        self.assertFalse((self.dest / "submit-flag" / "leak").exists())
        self.assertFalse((self.dest / "submit-flag" / "SKILL.md").exists())

    def test_refuses_a_symlinked_skill_directory(self):
        elsewhere = self.dir / "elsewhere"
        elsewhere.mkdir()
        (elsewhere / "SKILL.md").write_text("body\n", encoding="utf-8")
        self.source.mkdir()
        os.symlink(elsewhere, self.source / "linked")

        with self.assertRaises(HarnessError):
            copy_skill_pack(str(self.source), str(self.dest))

    def test_refuses_a_special_file(self):
        directory = self.skill("submit-flag")
        os.mkfifo(directory / "pipe")

        with self.assertRaises(HarnessError) as ctx:
            copy_skill_pack(str(self.source), str(self.dest))

        self.assertIn("special file", str(ctx.exception))

    def test_rejects_a_missing_source(self):
        with self.assertRaises(HarnessError):
            copy_skill_pack(str(self.source), str(self.dest))

    def test_materializer_is_absent_without_a_configured_source(self):
        self.assertIsNone(skills_materializer(""))

    def test_workspace_runs_the_materializer(self):
        self.skill("submit-flag")
        workspace = OSWorkspace()
        dirs = workspace.prepare_run(
            str(self.dir / "run"), "run-1", skills_materializer(str(self.source))
        )
        self.assertTrue((Path(dirs.skills_dir()) / "submit-flag" / "SKILL.md").is_file())

    def test_workspace_without_a_hook_leaves_an_empty_mount(self):
        dirs = OSWorkspace().prepare_run(str(self.dir / "run"), "run-1")
        self.assertEqual(os.listdir(dirs.skills_dir()), [])


if __name__ == "__main__":
    unittest.main()

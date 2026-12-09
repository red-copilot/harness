"""Protocol report recovery tests, ported from engine/report_extract_test.go."""

import unittest

from red_harness.engine.report import ReportError, decode_report


class DecodeReportTests(unittest.TestCase):
    def test_finds_the_real_object(self) -> None:
        cases = [
            (
                "bare object",
                '{"board_revision":5,"intents":[{"description":"scan"}]}',
                "scan",
            ),
            (
                "placeholder before the real object",
                '{...}\\n{"board_revision":5,"intents":[{"description":"scan"}]}',
                "scan",
            ),
            (
                "fenced block after prose",
                'Here is my plan:\n```json\n{"board_revision":5,"intents":[{"description":"scan"}]}\n```\nDone.',
                "scan",
            ),
            (
                "two objects, first wins",
                '{"board_revision":5,"intents":[{"description":"first"}]} '
                '{"board_revision":5,"intents":[{"description":"second"}]}',
                "first",
            ),
        ]
        for name, payload, want in cases:
            with self.subTest(name):
                got = decode_report(payload)
                self.assertEqual(len(got["intents"]), 1)
                self.assertEqual(got["intents"][0]["description"], want)

    def test_placeholder_only_fails_with_snippet(self) -> None:
        with self.assertRaises(ReportError) as ctx:
            decode_report("{...}")
        self.assertIn('rejected payload starts "{...}"', str(ctx.exception))

    def test_empty_fails(self) -> None:
        with self.assertRaises(ReportError):
            decode_report("   \n")

    def test_non_object_candidates_fail_closed(self) -> None:
        with self.assertRaises(ReportError):
            decode_report('["not an object"]')

    def test_string_braces_do_not_confuse_balancing(self) -> None:
        payload = '{"note":"a } inside a string","board_revision":1}'
        self.assertEqual(decode_report(payload)["board_revision"], 1)


if __name__ == "__main__":
    unittest.main()

"""Tests for the shared identifier rules (port of internal/naming/naming_test.go)."""

import unittest

from red_harness.adapters.naming import identifier


class NamingTests(unittest.TestCase):
    def test_identifier_keeps_safe_characters_and_replaces_the_rest(self):
        cases = [
            ("run-1_session", "x", "run-1_session"),
            ("run/1 session", "x", "run_1_session"),
            ("\u5bb9\u5668-1", "x", "__-1"),
            ("", "target", "target"),
        ]
        for value, fallback, want in cases:
            with self.subTest(value=value):
                self.assertEqual(identifier(value, fallback), want)

    def test_identifier_is_stable_for_docker_and_pi(self):
        # Both adapters derive names through the same function; dots and
        # slashes must never leak into a container name or RPC session id.
        self.assertEqual(identifier("a.b/c d", "fallback"), "a_b_c_d")
        self.assertEqual(identifier("..", "fallback"), "__")


if __name__ == "__main__":
    unittest.main()

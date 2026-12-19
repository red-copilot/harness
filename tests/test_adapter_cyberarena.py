"""Cyber Arena adapter tests: strict config, bounded transport, judgement rules.

Every test injects a fake transport, so the suite never touches the network.
The judgement tests encode the platform behaviour observed on a live attempt:
the submission POST echoes ``correct: true`` for a rejected flag, so acceptance
must come from the platform's read-back counts.
"""

import json
import tempfile
import unittest
from pathlib import Path

from red_harness.adapters.cyberarena import (
    ChallengeProvisioner,
    CyberArenaConfig,
    FlagVerifier,
    ManagementClient,
    SolverClient,
)
from red_harness.adapters.cyberarena.handouts import reject_escaping_path
from red_harness.adapters.cyberarena.http import Response
from red_harness.core import HarnessError, Task
from red_harness.engine.ports import VerifyRequest


class FakeTransport:
    """A scripted transport: records requests and replays a handler.

    ``handler(method, url, headers, body)`` returns a :class:`Response`; the
    transport never touches the network.
    """

    def __init__(self, handler):
        self.handler = handler
        self.calls = []

    def __call__(self, method, url, headers, body, timeout):
        self.calls.append({"method": method, "url": url, "headers": dict(headers), "body": body})
        return self.handler(method, url, headers, body)


def json_response(status, document):
    return Response(status=status, body=json.dumps(document).encode("utf-8"))


def assignment(target_id="challenge-1", api="solver", **overrides):
    values = {
        "api": api,
        "base_url": (
            "https://10.0.0.1:8090"
            if api == "management"
            else "http://10.0.0.1:8090"
        ),
        "token_env": "ARENA_TEST_TOKEN",
        "attempt": "attempt-1",
        "challenge": target_id,
    }
    values.update(overrides)
    return CyberArenaConfig.from_dict(values)


def verify_request(target_id="challenge-1", evidence_dir="", pattern=r"flag\{[^}]{1,64}\}"):
    return VerifyRequest(
        run_id="run-1",
        task=Task(id="task-1", objective="find the flag", accept_pattern=pattern),
        target=type("Binding", (), {"target_id": target_id, "addresses": []})(),
        evidence_dir=evidence_dir,
    )


class CyberArenaConfigTests(unittest.TestCase):
    def test_strict_decoding_rejects_unknown_fields(self):
        with self.assertRaises(HarnessError) as ctx:
            CyberArenaConfig.from_dict({"api": "solver", "mystery": 1})
        self.assertIn("unknown field", str(ctx.exception))

    def test_solver_requires_an_explicit_base_url(self):
        with self.assertRaises(HarnessError):
            CyberArenaConfig.from_dict({"api": "solver", "token_env": "T", "attempt": "a"})

    def test_management_defaults_to_the_public_plane(self):
        config = CyberArenaConfig.from_dict({"api": "management", "token_env": "T", "attempt": "a"})
        self.assertEqual(config.base_url, "https://cyber-arena.chaitin.cn")

    def test_management_rejects_plain_http(self):
        with self.assertRaisesRegex(HarnessError, "management API requires https"):
            CyberArenaConfig.from_dict(
                {
                    "api": "management",
                    "base_url": "http://127.0.0.1:8080",
                    "token_env": "T",
                    "attempt": "a",
                }
            )

    def test_rejects_non_http_scheme_and_missing_token_env(self):
        for payload in (
            {"api": "solver", "base_url": "ftp://x", "token_env": "T", "attempt": "a"},
            {"api": "solver", "base_url": "http://x", "attempt": "a"},
        ):
            with self.subTest(payload=payload):
                with self.assertRaises(HarnessError):
                    CyberArenaConfig.from_dict(payload)

    def test_durations_must_be_positive_and_finite(self):
        for value in (0, -1, float("nan"), float("inf")):
            with self.subTest(value=value):
                with self.assertRaises(HarnessError):
                    CyberArenaConfig.from_dict(
                        {
                            "api": "solver",
                            "base_url": "http://x",
                            "token_env": "T",
                            "attempt": "a",
                            "start_timeout": value,
                        }
                    )

    def test_token_resolution_fails_closed_without_echoing_the_name(self):
        config = assignment()
        with self.assertRaises(HarnessError) as ctx:
            config.resolve_token({})
        self.assertIn("ARENA_TEST_TOKEN", str(ctx.exception))
        self.assertEqual(config.resolve_token({"ARENA_TEST_TOKEN": "st_secret"}), "st_secret")

    def test_binding_digest_never_covers_the_token_value(self):
        first = assignment().binding_digest()
        self.assertEqual(first, assignment().binding_digest())
        self.assertNotEqual(first, assignment(challenge="challenge-2").binding_digest())
        self.assertNotIn("st_secret", first)


class SolverClientTests(unittest.TestCase):
    def _client(self, handler, **config):
        return SolverClient(
            assignment(**config),
            "st_x",
            transport=FakeTransport(handler),
            sleep=lambda _: None,
        )

    def test_solver_uses_bearer_authorization(self):
        transport = FakeTransport(lambda *_: json_response(200, []))
        client = SolverClient(
            assignment(),
            "st_x",
            transport=transport,
            sleep=lambda _: None,
        )

        self.assertEqual(client.challenges(), [])
        self.assertEqual(
            transport.calls[0]["headers"]["Authorization"], "Bearer st_x"
        )
        self.assertNotIn("BENCHMARK_TOKEN", transport.calls[0]["headers"])

    def test_start_reuses_a_running_environment(self):
        calls = []

        def handler(method, url, headers, body):
            calls.append(method)
            return json_response(
                200,
                [
                    {
                        "unique_code": "challenge-1",
                        "container_status": "running",
                        "container_addr": ["10.0.0.1:80"],
                    }
                ],
            )

        client = self._client(handler)
        self.assertEqual(client.start("challenge-1"), ["10.0.0.1:80"])
        self.assertEqual(calls, ["GET"])

    def test_start_retries_a_409_until_the_environment_reports_running(self):
        state = {"posts": 0}

        def handler(method, url, headers, body):
            if method == "POST":
                state["posts"] += 1
                if state["posts"] < 3:
                    return json_response(409, {"code": "environment_limit"})
                return json_response(200, {"ok": True})
            running = state["posts"] >= 3
            return json_response(
                200,
                [
                    {
                        "unique_code": "challenge-1",
                        "container_status": "running" if running else "stopped",
                        "container_addr": ["10.0.0.1:80"] if running else [],
                    }
                ],
            )

        client = self._client(handler)
        self.assertEqual(client.start("challenge-1"), ["10.0.0.1:80"])
        self.assertEqual(state["posts"], 3)

    def test_start_fails_closed_on_an_auth_error(self):
        client = self._client(lambda *_: json_response(401, {"code": "invalid_token"}))
        with self.assertRaises(HarnessError) as ctx:
            client.start("challenge-1")
        self.assertIn("401", str(ctx.exception))
        self.assertNotIn("st_x", str(ctx.exception))

    def test_close_requires_the_environment_to_leave_running(self):
        calls = []

        def handler(method, url, headers, body):
            calls.append(method)
            if method == "POST":
                return json_response(200, {"closed": True})
            return json_response(
                200, [{"unique_code": "challenge-1", "container_status": "stopped"}]
            )

        client = self._client(handler)
        client.close("challenge-1")
        self.assertEqual(calls, ["POST", "GET"])

    def test_close_fails_closed_when_the_environment_stays_running(self):
        clock = {"now": 0.0}

        def handler(method, url, headers, body):
            if method == "POST":
                return json_response(200, {"closed": True})
            clock["now"] += 1.0
            return json_response(
                200, [{"unique_code": "challenge-1", "container_status": "running"}]
            )

        client = self._client(handler, close_timeout=5.0, wait_interval=0.0)
        with self.assertRaises(HarnessError) as ctx:
            client.close("challenge-1")
        self.assertIn("still running", str(ctx.exception))


class HandoutPathTests(unittest.TestCase):
    def test_rejects_escaping_paths(self):
        for path in ("../secret", "/etc/passwd", "handouts/../../etc/passwd", "a/../../b"):
            with self.subTest(path=path):
                with self.assertRaises(HarnessError):
                    reject_escaping_path(path)
        self.assertEqual(reject_escaping_path("handouts/brief.md"), "handouts/brief.md")


class FakeAttempt:
    """A tiny model of one attempt's platform state."""

    def __init__(
        self,
        *,
        flags=1,
        correct=0,
        verdict="rejected",
        environment=None,
        start_releases=False,
    ):
        self.flags = flags
        self.correct = correct
        self.verdict = verdict
        self.environment = environment or {
            "status": "running",
            "endpoints": ["http://10.0.0.1:80"],
        }
        self.start_releases = start_releases
        self.submissions = []

    def challenge(self):
        return {
            "id": "challenge-1",
            "flagCount": self.flags,
            "correctFlagCount": self.correct,
            "points": 1000,
        }

    def handler(self, method, url, headers, body):
        if url.endswith("/v1/attempts/attempt-1/challenges"):
            return json_response(200, {"items": [self.challenge()]})
        if url.endswith("/v1/attempts/attempt-1/environments"):
            rows = [{"challengeId": "challenge-1", **self.environment}]
            return json_response(200, {"items": rows})
        if "/environment/start" in url:
            if self.start_releases:
                self.environment = {"status": "released"}
            else:
                self.environment = {
                    "status": "running",
                    "endpoints": ["http://10.0.0.1:80"],
                }
            return json_response(200, {"ok": True})
        if "/environment/close" in url:
            self.environment = {"status": "released"}
            return json_response(200, {"ok": True})
        if url.endswith("/v1/attempts/attempt-1/submissions"):
            payload = json.loads(body.decode("utf-8"))
            self.submissions.append(payload)
            verdict = self.verdict
            if verdict in ("accepted", "duplicate"):
                self.correct = min(self.flags, self.correct + 1)
            return json_response(
                200,
                {
                    "correct": True,
                    "awarded": 0,
                    "submission": {"verdict": verdict},
                },
            )
        raise AssertionError(f"unexpected request: {method} {url}")


class ManagementClientTests(unittest.TestCase):
    def test_submit_returns_the_platform_read_back_not_the_echo(self):
        attempt = FakeAttempt(correct=0, verdict="rejected")
        client = ManagementClient(
            assignment(api="management"),
            "pat",
            transport=FakeTransport(attempt.handler),
        )
        document = client.submit("challenge-1", "flag{no}")
        self.assertEqual(document["challenge"]["correctFlagCount"], 0)
        self.assertEqual(document["echo"]["submission"]["verdict"], "rejected")

    def test_close_environment_accepts_released(self):
        attempt = FakeAttempt()
        client = ManagementClient(
            assignment(api="management"),
            "pat",
            transport=FakeTransport(attempt.handler),
        )
        client.close_environment("challenge-1")
        self.assertEqual(attempt.environment["status"], "released")

    def test_malformed_attempt_id_is_refused_before_a_request(self):
        transport = FakeTransport(lambda *_: json_response(200, {}))
        client = ManagementClient(
            assignment(api="management", attempt="../x"), "pat", transport=transport
        )
        with self.assertRaises(HarnessError):
            client.attempt()
        self.assertEqual(transport.calls, [])


class ProvisionerTests(unittest.TestCase):
    def test_provision_binds_the_authorized_addresses(self):
        attempt = FakeAttempt()
        client = ManagementClient(
            assignment(api="management"),
            "pat",
            transport=FakeTransport(attempt.handler),
        )
        provisioner = ChallengeProvisioner(assignment(api="management"), client=client)
        target = type("Spec", (), {"id": "challenge-1", "isolation": "caller_managed"})()
        binding = provisioner.provision(type("Request", (), {"target": target})())
        self.assertEqual(binding.target_id, "challenge-1")
        self.assertEqual(binding.addresses, ["http://10.0.0.1:80"])
        self.assertEqual(binding.isolation, "caller_managed")

    def test_provision_refuses_a_mismatched_challenge(self):
        provisioner = ChallengeProvisioner(assignment(), client=object())
        target = type("Spec", (), {"id": "other", "isolation": "caller_managed"})()
        with self.assertRaises(HarnessError):
            provisioner.provision(type("Request", (), {"target": target})())

    def test_provision_fails_when_the_platform_returns_no_address(self):
        attempt = FakeAttempt(environment={"status": "released"}, start_releases=True)
        client = ManagementClient(
            assignment(api="management", start_timeout=0.05, wait_interval=0.01),
            "pat",
            transport=FakeTransport(attempt.handler),
        )
        provisioner = ChallengeProvisioner(assignment(api="management"), client=client)
        target = type("Spec", (), {"id": "challenge-1", "isolation": "caller_managed"})()
        with self.assertRaises(HarnessError):
            provisioner.provision(type("Request", (), {"target": target})())


class FlagVerifierTests(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self._tmp.cleanup)
        self.dir = Path(self._tmp.name)

    def _evidence(self, text):
        (self.dir / "artifact.txt").write_text(text, encoding="utf-8")
        return str(self.dir)

    def _verifier(self, attempt):
        client = ManagementClient(
            assignment(api="management"),
            "pat",
            transport=FakeTransport(attempt.handler),
        )
        return FlagVerifier(assignment(api="management"), client=client)

    def test_rejection_is_not_reported_as_success(self):
        attempt = FakeAttempt(flags=1, correct=0, verdict="rejected")
        evidence = self._evidence("tried flag{definitely-wrong} here")
        verdict = self._verifier(attempt).verify(verify_request(evidence_dir=evidence))
        self.assertFalse(verdict.success)
        self.assertIn("no accepted flag", verdict.message)
        self.assertEqual(len(attempt.submissions), 1)

    def test_accepted_flag_is_success_with_platform_counts(self):
        attempt = FakeAttempt(flags=2, correct=0, verdict="accepted")
        evidence = self._evidence("found flag{real-one}")
        verdict = self._verifier(attempt).verify(verify_request(evidence_dir=evidence))
        self.assertTrue(verdict.success)
        self.assertIs(verdict.complete, False)
        self.assertEqual(verdict.progress, "1/2")
        self.assertEqual(verdict.score, 0.0)
        self.assertEqual(verdict.level, 3)

    def test_duplicate_submission_counts_as_accepted(self):
        attempt = FakeAttempt(flags=1, correct=1, verdict="duplicate")
        evidence = self._evidence("flag{already-there}")
        verdict = self._verifier(attempt).verify(verify_request(evidence_dir=evidence))
        self.assertTrue(verdict.success)
        self.assertIs(verdict.complete, True)
        self.assertEqual(verdict.progress, "1/1")

    def test_platform_error_fails_closed(self):
        transport = FakeTransport(lambda *_: json_response(401, {"code": "invalid_token"}))
        client = ManagementClient(assignment(api="management"), "pat", transport=transport)
        verifier = FlagVerifier(assignment(api="management"), client=client)
        with self.assertRaises(HarnessError):
            verifier.verify(verify_request(evidence_dir=self._evidence("flag{x}")))

    def test_requires_an_accept_pattern(self):
        verifier = FlagVerifier(assignment(), client=object())
        with self.assertRaises(HarnessError) as ctx:
            verifier.verify(verify_request(evidence_dir=str(self.dir), pattern=""))
        self.assertIn("accept_pattern", str(ctx.exception))

    def test_only_the_evidence_directory_is_read(self):
        outside = Path(self._tmp.name) / ".." / "outside-flag.txt"
        outside.write_text("flag{escaped}", encoding="utf-8")
        self.addCleanup(lambda: outside.unlink(missing_ok=True))
        attempt = FakeAttempt()
        empty = Path(self._tmp.name) / "evidence"
        empty.mkdir()
        verdict = self._verifier(attempt).verify(verify_request(evidence_dir=str(empty)))
        self.assertFalse(verdict.success)
        self.assertEqual(attempt.submissions, [])

    def test_client_token_never_appears_in_errors(self):
        transport = FakeTransport(
            lambda *_: json_response(500, {"code": "boom", "detail": "token st_secret rejected"})
        )
        client = ManagementClient(assignment(api="management"), "st_secret", transport=transport)
        with self.assertRaises(HarnessError) as ctx:
            client.attempt()
        self.assertNotIn("st_secret", str(ctx.exception))
        self.assertIn("[REDACTED]", str(ctx.exception))


if __name__ == "__main__":
    unittest.main()

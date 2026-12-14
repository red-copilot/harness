"""Behavioural tests for the light SaaS control plane.

The tests exercise the real FastAPI application, the real kernel Runner and
the real SQLite journal. They do not require Docker or model credentials: the
scripted preset runs the model-free closed loop through the actual kernel.
"""

from __future__ import annotations

import sys
import tempfile
import time
import unittest
from pathlib import Path

SAAS_DIR = Path(__file__).resolve().parents[1]
REPO_ROOT = SAAS_DIR.parent
for path in (str(SAAS_DIR), str(REPO_ROOT)):
    if path not in sys.path:
        sys.path.insert(0, path)

from fastapi.testclient import TestClient  # noqa: E402
from saas_api.app import create_app  # noqa: E402
from saas_api.settings import Settings  # noqa: E402


class ApiTestCase(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        root = Path(self.tmp.name)
        self.settings = Settings(
            db_path=root / "saas.db",
            state_path=root / "state.json",
            presets_dir=(SAAS_DIR / "presets").resolve(),
            workspace_root=root / "workspaces",
            web_dist=(SAAS_DIR / "web" / "dist").resolve(),
            max_sessions=4,
            max_queued=2,
            write_token="",
        )
        self.client = TestClient(create_app(self.settings))
        self.client.__enter__()
        self.addCleanup(self.client.__exit__, None, None, None)

    def start_scripted(self, *, key: str = "", objective: str = "probe login") -> dict:
        payload = {
            "preset_id": "scripted-smoke",
            "target_id": "scripted-local",
            "task": {"id": "task-smoke", "objective": objective},
        }
        if key:
            payload["idempotency_key"] = key
        response = self.client.post("/api/runs", json=payload)
        self.assertEqual(response.status_code, 201, response.text)
        return response.json()

    def wait_terminal(self, run_id: str, timeout: float = 20.0) -> dict:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            response = self.client.get(f"/api/runs/{run_id}")
            self.assertEqual(response.status_code, 200, response.text)
            detail = response.json()
            if detail.get("phase") == "terminal":
                return detail
            time.sleep(0.1)
        self.fail(f"run {run_id} did not reach terminal state")


class HealthAndConfigTests(ApiTestCase):
    def test_health_reports_control_plane_and_schema(self) -> None:
        response = self.client.get("/api/health")
        self.assertEqual(response.status_code, 200)
        body = response.json()
        self.assertEqual(body["status"], "ok")
        self.assertEqual(body["schema"], 6)
        self.assertEqual(body["mode"], "local")
        self.assertTrue(body["lease"]["held"])

    def test_presets_are_server_authored_and_hide_config(self) -> None:
        response = self.client.get("/api/presets")
        self.assertEqual(response.status_code, 200)
        presets = {item["id"]: item for item in response.json()}
        self.assertIn("scripted-smoke", presets)
        self.assertIn("pi-local", presets)
        self.assertNotIn("config", presets["scripted-smoke"])
        self.assertIn("secret_names", presets["pi-local"])

    def test_request_cannot_smuggle_execution_fields(self) -> None:
        response = self.client.post(
            "/api/runs",
            json={
                "preset_id": "scripted-smoke",
                "target_id": "scripted-local",
                "task": {"objective": "probe"},
                "image": "attacker/evil:latest",
            },
        )
        self.assertEqual(response.status_code, 400)
        self.assertEqual(response.json()["code"], "invalid_request")

    def test_unknown_preset_or_target_is_not_found(self) -> None:
        bad_preset = self.client.post(
            "/api/runs",
            json={
                "preset_id": "nope",
                "target_id": "scripted-local",
                "task": {"objective": "probe"},
            },
        )
        self.assertEqual(bad_preset.status_code, 404)
        bad_target = self.client.post(
            "/api/runs",
            json={
                "preset_id": "scripted-smoke",
                "target_id": "nope",
                "task": {"objective": "probe"},
            },
        )
        self.assertEqual(bad_target.status_code, 404)

    def test_scripted_preset_rejects_non_loopback_target(self) -> None:
        created = self.client.post(
            "/api/targets",
            json={"id": "remote", "name": "Remote", "addresses": ["10.0.0.5:80"]},
        )
        self.assertEqual(created.status_code, 201)
        response = self.client.post(
            "/api/runs",
            json={
                "preset_id": "scripted-smoke",
                "target_id": "remote",
                "task": {"objective": "probe"},
            },
        )
        self.assertEqual(response.status_code, 400)
        self.assertEqual(response.json()["code"], "invalid_request")
        self.assertIn("loopback", response.json()["error"])

    def test_operator_audit_records_writes(self) -> None:
        run_id = self.start_scripted()["run_id"]
        self.wait_terminal(run_id)
        audit = self.client.get("/api/audit?limit=20").json()
        actions = [entry["action"] for entry in audit]
        self.assertIn("run.start", actions)
        self.assertEqual(audit[-1]["prev_hash"], audit[-2]["hash"] if len(audit) > 1 else "0" * 64)


class ScriptedRunTests(ApiTestCase):
    def test_scripted_loop_succeeds_and_projects_all_views(self) -> None:
        started = self.start_scripted(key="idem-1")
        self.assertIn("run_id", started)
        self.assertFalse(started["reused"])
        run_id = started["run_id"]

        detail = self.wait_terminal(run_id)
        self.assertEqual(detail["outcome"], "succeeded", detail.get("error"))
        self.assertEqual(detail["verdict"]["authority"], "verifier")
        self.assertTrue(detail["verdict"]["success"])
        self.assertEqual(detail["verdict"]["level"], 3)
        self.assertTrue(detail["chain_ok"])
        self.assertEqual(detail["preset_id"], "scripted-smoke")
        self.assertGreaterEqual(detail["artifacts"], 1)

        graph = self.client.get(f"/api/runs/{run_id}/graph")
        self.assertEqual(graph.status_code, 200)
        graph_body = graph.json()
        kinds = {node["kind"] for node in graph_body["nodes"]}
        self.assertIn("goal", kinds)
        self.assertIn("intent", kinds)
        self.assertIn("finding", kinds)
        # The scripted loop asks for external verification instead of proving
        # the goal in-graph; the verifier is the authority for this Run.
        self.assertFalse(graph_body["goals_met"])
        self.assertGreaterEqual(graph_body["goals_total"], 1)

        board = self.client.get(f"/api/runs/{run_id}/board").json()
        self.assertTrue(any(claim["kind"] == "finding" for claim in board["claims"]))
        self.assertTrue(board["intents"])
        self.assertTrue(board["artifacts"])

        verdict = self.client.get(f"/api/runs/{run_id}/verdict").json()
        self.assertEqual(verdict["verdict"]["authority"], "verifier")

        provenance = self.client.get(f"/api/runs/{run_id}/provenance").json()
        self.assertEqual(provenance["authority"], "verifier")
        # This scripted loop succeeds via the external verifier, not an
        # in-graph proves edge, so it must not claim a graph proof.
        self.assertEqual(provenance["proofs"], [])
        self.assertTrue(provenance["goals"])
        self.assertTrue(provenance["verdict"]["success"])

        path = self.client.get(f"/api/runs/{run_id}/path").json()
        self.assertTrue(path["solved"])
        self.assertIn("verdict", path)

        explain = self.client.get(f"/api/runs/{run_id}/explain").json()
        self.assertEqual(explain["class"], "solved")

        chain = self.client.get(f"/api/runs/{run_id}/chain").json()
        self.assertTrue(chain["ok"])
        self.assertEqual(chain["records"], chain["head_seq"])
        self.assertEqual(chain["manifest_digest"], detail["manifest"]["manifest_digest"])

        events = self.client.get(f"/api/runs/{run_id}/events").json()
        types = [item["type"] for item in events["items"]]
        self.assertIn("run.created", types)
        self.assertIn("verifier.completed", types)
        self.assertIn("run.finalized", types)

        report_md = self.client.get(f"/api/runs/{run_id}/report?format=md")
        self.assertEqual(report_md.status_code, 200)
        self.assertIn("行动报告", report_md.text)
        report_json = self.client.get(f"/api/runs/{run_id}/report?format=json")
        self.assertEqual(report_json.status_code, 200)
        self.assertEqual(report_json.json()["outcome"], "succeeded")

        review = self.client.get(f"/api/runs/{run_id}/review").json()
        self.assertEqual(review["chain"], "verified")
        self.assertEqual(review["replay"], "verified")
        # The graph was not proven; the verifier is the success authority.
        self.assertFalse(review["goals_met"])
        self.assertEqual(review["authority"], "verifier")

    def test_idempotency_returns_existing_run_and_rejects_changed_body(self) -> None:
        first = self.start_scripted(key="same-key")
        second = self.start_scripted(key="same-key")
        self.assertEqual(first["run_id"], second["run_id"])
        self.assertTrue(second["reused"])

        conflict = self.client.post(
            "/api/runs",
            json={
                "preset_id": "scripted-smoke",
                "target_id": "scripted-local",
                "task": {"id": "task-smoke", "objective": "different"},
                "idempotency_key": "same-key",
            },
        )
        self.assertEqual(conflict.status_code, 409)
        self.assertEqual(conflict.json()["code"], "idempotency_conflict")

    def test_list_runs_filters_and_summary(self) -> None:
        run_id = self.start_scripted()["run_id"]
        self.wait_terminal(run_id)
        listed = self.client.get("/api/runs?limit=10").json()
        self.assertTrue(any(item["run_id"] == run_id for item in listed))
        filtered = self.client.get(
            "/api/runs?outcome=succeeded&target_id=scripted-local&q=probe"
        ).json()
        self.assertTrue(any(item["run_id"] == run_id for item in filtered))
        none = self.client.get("/api/runs?outcome=cancelled").json()
        self.assertFalse(any(item["run_id"] == run_id for item in none))

        summary = self.client.get("/api/summary").json()
        self.assertGreaterEqual(summary["succeeded"], 1)
        self.assertEqual(summary["terminal"], summary["succeeded"] + summary["by_outcome"].get("failed", 0))

    def test_artifact_content_download_and_corruption_check(self) -> None:
        run_id = self.start_scripted()["run_id"]
        self.wait_terminal(run_id)
        artifacts = self.client.get(f"/api/runs/{run_id}/artifacts").json()
        self.assertTrue(artifacts)
        artifact = artifacts[0]
        response = self.client.get(
            f"/api/runs/{run_id}/artifacts/{artifact['id']}/content?inline=1"
        )
        self.assertEqual(response.status_code, 200)
        self.assertEqual(response.headers["X-Content-SHA256"], artifact["sha256"])
        self.assertEqual(response.headers["X-Content-Type-Options"], "nosniff")
        self.assertEqual(len(response.content), artifact["size"])
        bad = self.client.get(
            f"/api/runs/{run_id}/artifacts/not-a-digest/content"
        )
        self.assertEqual(bad.status_code, 400)
        missing = self.client.get(
            f"/api/runs/{run_id}/artifacts/{'0' * 64}/content"
        )
        self.assertEqual(missing.status_code, 404)

    def test_cancel_unknown_run_fails_closed(self) -> None:
        response = self.client.post("/api/runs/missing/cancel")
        self.assertEqual(response.status_code, 409)
        self.assertEqual(response.json()["code"], "run_not_live")

    def test_resume_terminal_run_is_refused(self) -> None:
        run_id = self.start_scripted()["run_id"]
        self.wait_terminal(run_id)
        response = self.client.post(f"/api/runs/{run_id}/resume", json={})
        self.assertEqual(response.status_code, 409)
        self.assertEqual(response.json()["code"], "resume_refused")

    def test_hint_writes_to_run_workspace(self) -> None:
        run_id = self.start_scripted()["run_id"]
        self.wait_terminal(run_id)
        # The run is terminal: hint must be refused rather than writing stale state.
        refused = self.client.post(
            f"/api/runs/{run_id}/hint", json={"text": "try /admin"}
        )
        self.assertEqual(refused.status_code, 409)
        self.assertEqual(refused.json()["code"], "run_not_live")


class TargetTests(ApiTestCase):
    def test_target_crud_and_reference_guard(self) -> None:
        created = self.client.post(
            "/api/targets",
            json={
                "id": "t-local",
                "name": "Local target",
                "addresses": ["127.0.0.1:18081"],
                "notes": "authorized lab target",
            },
        )
        self.assertEqual(created.status_code, 201)
        target = created.json()
        etag = target["etag"]

        patched = self.client.patch(
            "/api/targets/t-local",
            json={"notes": "updated"},
            headers={"If-Match": etag},
        )
        self.assertEqual(patched.status_code, 200)
        self.assertEqual(patched.json()["notes"], "updated")

        stale = self.client.patch(
            "/api/targets/t-local",
            json={"notes": "stale"},
            headers={"If-Match": etag},
        )
        self.assertEqual(stale.status_code, 409)
        self.assertEqual(stale.json()["code"], "etag_mismatch")

        # A run referencing the target blocks deletion.
        started = self.client.post(
            "/api/runs",
            json={
                "preset_id": "scripted-smoke",
                "target_id": "t-local",
                "task": {"objective": "probe"},
            },
        )
        self.assertEqual(started.status_code, 201, started.text)
        self.wait_terminal(started.json()["run_id"])
        blocked = self.client.delete("/api/targets/t-local")
        self.assertEqual(blocked.status_code, 409)
        self.assertEqual(blocked.json()["code"], "target_referenced")

        # A disposable target can be deleted.
        other = self.client.post(
            "/api/targets",
            json={"name": "Disposable", "addresses": ["127.0.0.1:18082"]},
        )
        self.assertEqual(other.status_code, 201)
        deleted = self.client.delete(f"/api/targets/{other.json()['id']}")
        self.assertEqual(deleted.status_code, 200)
        self.assertTrue(deleted.json()["deleted"])

    def test_capacity_reports_limits(self) -> None:
        body = self.client.get("/api/capacity").json()
        self.assertEqual(body["max_sessions"], 4)
        self.assertEqual(body["max_runs"], 2)
        self.assertEqual(body["max_queued"], 2)


class WriteAuthTests(unittest.TestCase):
    def test_bearer_token_required_when_configured(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            settings = Settings(
                db_path=root / "saas.db",
                state_path=root / "state.json",
                presets_dir=(SAAS_DIR / "presets").resolve(),
                workspace_root=root / "workspaces",
                web_dist=(SAAS_DIR / "web" / "dist").resolve(),
                write_token="secret-token",
            )
            with TestClient(create_app(settings)) as client:
                read = client.get("/api/targets")
                self.assertEqual(read.status_code, 200)
                denied = client.post(
                    "/api/targets",
                    json={"name": "x", "addresses": ["127.0.0.1:9"]},
                )
                self.assertEqual(denied.status_code, 401)
                self.assertEqual(denied.json()["code"], "unauthorized")
                wrong = client.post(
                    "/api/targets",
                    json={"name": "x", "addresses": ["127.0.0.1:9"]},
                    headers={"Authorization": "Bearer wrong"},
                )
                self.assertEqual(wrong.status_code, 403)
                self.assertEqual(wrong.json()["code"], "forbidden")
                ok = client.post(
                    "/api/targets",
                    json={"name": "x", "addresses": ["127.0.0.1:9"]},
                    headers={"Authorization": "Bearer secret-token"},
                )
                self.assertEqual(ok.status_code, 201)
                session = client.get("/api/session").json()
                self.assertTrue(session["write_auth"])


class StreamTests(ApiTestCase):
    def test_sse_stream_emits_state_done_for_terminal_run(self) -> None:
        run_id = self.start_scripted()["run_id"]
        self.wait_terminal(run_id)
        with self.client.stream("GET", f"/api/runs/{run_id}/stream") as response:
            self.assertEqual(response.status_code, 200)
            self.assertIn("text/event-stream", response.headers["content-type"])
            chunks = []
            for line in response.iter_lines():
                if line:
                    chunks.append(line)
                if any("event: done" in chunk for chunk in chunks):
                    break
        joined = "\n".join(chunks)
        self.assertIn("event: state", joined)
        self.assertIn("event: done", joined)
        self.assertIn(run_id, joined)

    def test_sse_stream_unknown_run_emits_error(self) -> None:
        with self.client.stream("GET", "/api/runs/missing/stream") as response:
            lines = [line for line in response.iter_lines() if line]
        self.assertIn("event: error", "\n".join(lines))


if __name__ == "__main__":
    unittest.main()

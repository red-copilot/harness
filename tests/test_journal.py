"""Journal, manifest, checkpoint and board contract tests.

Ported from core/board_test.go, core/proof_test.go, core/manifest_test.go and
core/manifest_compat_test.go. The Python chain is canonical-JSON (sorted keys),
so it is self-consistent rather than byte-identical to a Go-written chain.
"""

import hashlib
import unittest
from dataclasses import replace
from datetime import datetime, timezone

from red_harness.core import (
    AgentDescriptor,
    Artifact,
    Claim,
    ClaimKind,
    CorruptJournal,
    Edge,
    EdgeRel,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentState,
    Node,
    NodeKind,
    NodeState,
    Observation,
    Phase,
    RunPolicy,
    ScopeManifest,
    State,
    TargetSpec,
    Task,
    VerifierDescriptor,
    canonical_json,
)
from red_harness.core import (
    dataclass_dict as dd,
)
from red_harness.journal import (
    RESUME_NORMALIZATIONS,
    Board,
    Checkpoint,
    Manifest,
    RecordType,
    decode_record,
    new_board,
    new_record,
    node_claim_id,
    record_types,
    verify_record_chain,
)

MANIFEST_DIGEST = "a" * 64


def at(seconds: int) -> datetime:
    return datetime.fromtimestamp(seconds, timezone.utc)


def artifact() -> Artifact:
    digest = hashlib.sha256(b"proof").hexdigest()
    return Artifact(
        id=digest,
        run_id="run-1",
        attempt_id="attempt-1",
        session_id="executor",
        name="proof.txt",
        media_type="text/plain",
        size=5,
        sha256=digest,
        created_at=at(1),
    )


def chain(items):
    prev = MANIFEST_DIGEST
    records = []
    for i, (typ, payload) in enumerate(items):
        record = new_record("run-1", i + 1, typ, at(1), payload, prev)
        records.append(record)
        prev = record.hash
    return records


def valid_records(art: Artifact):
    t = at(1)
    return [
        (RecordType.CLAIM_CREATED, {"claim": dd(_claim("origin", ClaimKind.ORIGIN))}),
        (RecordType.CLAIM_CREATED, {"claim": dd(_claim("goal", ClaimKind.GOAL))}),
        (RecordType.INTENT_PROPOSED, {"intent": dd(_intent("intent-1", ["origin"]))}),
        (RecordType.INTENT_CLAIMED, {"intent_id": "intent-1", "executor_id": "executor", "at": t}),
        (RecordType.ATTEMPT_STARTED, {"attempt": dd(_attempt())}),
        (RecordType.ARTIFACT_STORED, {"artifact": dd(art)}),
        (RecordType.OBSERVATION_CREATED, {"observation": dd(_observation(art))}),
        (RecordType.CLAIM_CREATED, {"claim": dd(_finding(art))}),
        (RecordType.ATTEMPT_CONCLUDED, {"attempt_id": "attempt-1", "conclusion": "execute", "at": t}),
        (RecordType.INTENT_CONCLUDED, {"intent_id": "intent-1", "result_claim_id": "claim-1", "at": t}),
    ]


def _claim(id_: str, kind: str) -> Claim:
    return Claim(id=id_, run_id="run-1", task_id="task-1", kind=kind, description="goal", created_at=at(1))


def _intent(id_: str, from_ids) -> Intent:
    return Intent(id=id_, run_id="run-1", from_claim_ids=list(from_ids), description="probe", state=IntentState.OPEN, created_at=at(1))


def _attempt(intent_id: str = "intent-1") -> IntentAttempt:
    return IntentAttempt(id="attempt-1", run_id="run-1", intent_id=intent_id, session_id="executor", phase=IntentAttemptPhase.RUNNING, started_at=at(1))


def _observation(art: Artifact) -> Observation:
    return Observation(id="obs-1", run_id="run-1", intent_id="intent-1", attempt_id="attempt-1", kind="probe.result", summary="observed", target="target-1", evidence=[art], created_at=at(1))


def _finding(art: Artifact) -> Claim:
    return Claim(
        id="claim-1",
        run_id="run-1",
        task_id="task-1",
        kind=ClaimKind.FINDING,
        description="found",
        observation_ids=["obs-1"],
        artifact_ids=[art.id],
        created_at=at(1),
    )


def _node(id_: str, kind: str, state: str, claim_id: str = "") -> Node:
    payload = {"claim_id": claim_id, "description": id_} if claim_id else None
    return Node(id=id_, run_id="run-1", kind=kind, state=state, created_at=at(1), updated_at=at(1), payload=payload)


def _proof_records(art: Artifact, tail=()):
    records = valid_records(art)
    records += [
        (RecordType.NODE_CREATED, {"node": dd(_node("origin", NodeKind.FACT, NodeState.CONFIRMED, "origin"))}),
        (RecordType.NODE_CREATED, {"node": dd(_node("goal", NodeKind.GOAL, NodeState.OPEN, "goal"))}),
        (RecordType.NODE_CREATED, {"node": dd(_node("intent-1", NodeKind.INTENT, NodeState.DONE))}),
        (RecordType.NODE_CREATED, {"node": dd(_node("claim-1", NodeKind.FINDING, NodeState.CONFIRMED, "claim-1"))}),
    ]
    return records + list(tail)


# --- record chain -------------------------------------------------------------


class RecordChainTests(unittest.TestCase):
    def test_record_types_sorted(self):
        types = record_types()
        self.assertEqual(types, sorted(types))
        self.assertIn("run.created", types)
        self.assertIn("intent.completed", types)
        # I9/I10/I11 added three audit records: pinned addresses, a rate
        # refusal and a pre-dispatch budget refusal.
        self.assertIn("intent.pinned", types)
        self.assertIn("scope.rate_limited", types)
        self.assertIn("budget.refused", types)
        self.assertEqual(len(types), 43)

    def test_new_record_seals_and_links(self):
        first = new_record("run-1", 1, RecordType.RUN_PHASE, at(1), {"from": "queued", "to": "provisioning", "at": at(1)}, MANIFEST_DIGEST)
        second = new_record("run-1", 2, RecordType.RUN_PHASE, at(1), {"from": "provisioning", "to": "running", "at": at(1)}, first.hash)
        self.assertEqual(second.prev_hash, first.hash)
        self.assertEqual(len(first.hash), 64)
        verify_record_chain(MANIFEST_DIGEST, [first, second])

    def test_unknown_type_rejected(self):
        with self.assertRaises(HarnessError):
            new_record("run-1", 1, "nope.type", at(1), {}, MANIFEST_DIGEST)

    def test_seq_and_time_required(self):
        with self.assertRaises(HarnessError):
            new_record("run-1", 0, RecordType.RUN_PHASE, at(1), {}, MANIFEST_DIGEST)
        with self.assertRaises(HarnessError):
            new_record("run-1", 1, RecordType.RUN_PHASE, None, {}, MANIFEST_DIGEST)

    def test_tamper_breaks_chain(self):
        records = chain([(RecordType.RUN_PHASE, {"from": "queued", "to": "provisioning", "at": at(1)})])
        records[0].payload["to"] = "running"
        with self.assertRaises(CorruptJournal):
            verify_record_chain(MANIFEST_DIGEST, records)

    def test_prev_hash_mismatch(self):
        records = chain([(RecordType.RUN_PHASE, {"from": "queued", "to": "provisioning", "at": at(1)})])
        records[0].prev_hash = "b" * 64
        with self.assertRaises(CorruptJournal):
            verify_record_chain(MANIFEST_DIGEST, records)

    def test_bad_digest(self):
        with self.assertRaises(HarnessError):
            verify_record_chain("short", [])

    def test_decode_unknown_and_version(self):
        record = new_record("run-1", 1, RecordType.RUN_PHASE, at(1), {"from": "queued", "to": "running", "at": at(1)}, MANIFEST_DIGEST)
        self.assertEqual(decode_record(record)["to"], "running")
        bumped = replace(record, schema_version=99)
        with self.assertRaises(HarnessError):
            decode_record(bumped)


# --- manifest -----------------------------------------------------------------


def manifest(**overrides) -> Manifest:
    base = dict(
        schema_version=5,
        run_id="run-1",
        task=Task(id="task-1", objective="prove it"),
        target=TargetSpec(id="target-1", isolation="caller_managed"),
        policy=RunPolicy(),
        reasoner=AgentDescriptor(id="reasoner"),
        executor=AgentDescriptor(id="executor"),
        verifier=VerifierDescriptor(id="verifier"),
        created_at=at(1),
    )
    base.update(overrides)
    return Manifest(**base)


class ManifestTests(unittest.TestCase):
    def test_digest_is_64_hex(self):
        digest = manifest().digest()
        self.assertEqual(len(digest), 64)
        int(digest, 16)

    def test_normalization_is_stable(self):
        m = manifest()
        self.assertEqual(m.digest(), m.normalized().digest())

    def test_scope_changes_digest(self):
        scoped = manifest(
            scope=ScopeManifest(id="scope-1", authorization_ref="auth-1", cidrs=["10.0.0.0/8"])
        )
        self.assertNotEqual(scoped.digest(), manifest().digest())

    def test_rejects_bad_schema_and_fields(self):
        with self.assertRaises(HarnessError):
            manifest(schema_version=4).digest()
        with self.assertRaises(HarnessError):
            manifest(run_id="").digest()
        with self.assertRaises(HarnessError):
            manifest(task=Task(id="", objective="x")).digest()
        with self.assertRaises(HarnessError):
            manifest(target=TargetSpec(id="t", isolation="shared")).digest()

    def test_rejects_negative_budget(self):
        policy = RunPolicy()
        policy.budget.wall_time = -1
        with self.assertRaises(HarnessError):
            manifest(policy=policy).digest()


# --- board --------------------------------------------------------------------


class BoardTests(unittest.TestCase):
    def test_observation_decoders_preserve_fact_graph_edges(self):
        data = {
            "id": "obs-1", "run_id": "run-1", "intent_id": "intent-1",
            "attempt_id": "attempt-1", "kind": "probe.result", "target": "target-1",
            "created_at": at(1).isoformat(),
            "facts": [{
                "kind": "endpoint", "subject": "app", "predicate": "surface", "value": "/login",
                "edge_source": "app", "edge_relation": "exposes", "edge_target": "/login",
            }],
        }
        from red_harness.journal.decoders import _observation_from
        from red_harness.store.projection import decode_observation

        for observation in (_observation_from(data), decode_observation(data)):
            fact = observation.facts[0]
            self.assertEqual((fact.edge_source, fact.edge_relation, fact.edge_target), ("app", "exposes", "/login"))

    def test_apply_and_validate(self):
        art = artifact()
        records = chain(valid_records(art))
        board = new_board("run-1")
        board.apply_all(records)
        self.assertEqual(board.revision, len(records))
        self.assertEqual((len(board.claims), len(board.intents), len(board.attempts), len(board.observations), len(board.artifacts)), (3, 1, 1, 1, 1))
        self.assertEqual(board.intents[0].state, IntentState.CONCLUDED)
        self.assertEqual(board.attempts[0].phase, IntentAttemptPhase.CONCLUDED)

    def test_non_board_record_leaves_revision(self):
        board = new_board("run-1")
        record = new_record("run-1", 1, RecordType.RUN_PHASE, at(1), {"from": "queued", "to": "provisioning", "at": at(1)}, MANIFEST_DIGEST)
        board.apply(record)
        self.assertEqual(board.revision, 0)

    def test_rejects_invalid_sequences(self):
        art = artifact()

        def mutate(index, payload_typ, payload):
            records = valid_records(art)
            records[index] = (payload_typ, payload)
            return records

        cases = {
            "intent missing source claim": mutate(2, RecordType.INTENT_PROPOSED, {"intent": dd(_intent("intent-1", ["missing"]))}),
            "finding without observation": mutate(7, RecordType.CLAIM_CREATED, {"claim": dd(Claim(id="claim-1", run_id="run-1", task_id="task-1", kind=ClaimKind.FINDING, description="found", created_at=at(1)))}),
            "conclude missing result claim": mutate(9, RecordType.INTENT_CONCLUDED, {"intent_id": "intent-1", "result_claim_id": "missing", "at": at(1)}),
            "observation without evidence": mutate(6, RecordType.OBSERVATION_CREATED, {"observation": dd(Observation(id="obs-1", run_id="run-1", intent_id="intent-1", attempt_id="attempt-1", kind="k", summary="s", target="target-1", evidence=[], created_at=at(1)))}),
            "attempt without intent": mutate(4, RecordType.ATTEMPT_STARTED, {"attempt": dd(_attempt("missing"))}),
        }
        for name, records in cases.items():
            with self.subTest(name):
                with self.assertRaises(HarnessError):
                    new_board("run-1").apply_all(chain(records))

    def test_duplicate_and_cross_run(self):
        claim = dd(_claim("origin", ClaimKind.ORIGIN))
        records = chain([(RecordType.CLAIM_CREATED, {"claim": claim}), (RecordType.CLAIM_CREATED, {"claim": claim})])
        with self.assertRaises(HarnessError):
            new_board("run-1").apply_all(records)
        other = new_record("run-2", 1, RecordType.CLAIM_CREATED, at(1), {"claim": claim}, MANIFEST_DIGEST)
        with self.assertRaises(HarnessError):
            new_board("run-1").apply(other)

    def test_validate_detects_dangling_evidence(self):
        art = artifact()
        board = Board(
            run_id="run-1",
            claims=[
                _claim("origin", ClaimKind.ORIGIN),
                Claim(id="finding", run_id="run-1", task_id="task-1", kind=ClaimKind.FINDING, description="found", observation_ids=["obs-1"], created_at=at(1)),
            ],
            intents=[_intent("intent-1", ["origin"])],
            attempts=[_attempt()],
            observations=[_observation(art)],
        )
        with self.assertRaises(HarnessError):
            board.validate()
        board.artifacts = [art]
        board.claims[1].artifact_ids = [art.id]
        board.validate()

    def test_resume_normalization(self):
        records = chain(
            [
                (RecordType.CLAIM_CREATED, {"claim": dd(_claim("origin", ClaimKind.ORIGIN))}),
                (RecordType.INTENT_PROPOSED, {"intent": dd(_intent("intent-1", ["origin"]))}),
                (RecordType.INTENT_CLAIMED, {"intent_id": "intent-1", "executor_id": "executor", "at": at(1)}),
                (RecordType.ATTEMPT_STARTED, {"attempt": dd(_attempt())}),
                (RecordType.RUN_RESUMED, {"head_seq": 4, "normalizations": RESUME_NORMALIZATIONS, "at": at(1)}),
            ]
        )
        board = new_board("run-1")
        board.apply_all(records)
        self.assertEqual(board.revision, 5)
        self.assertEqual(board.intents[0].state, IntentState.OPEN)
        self.assertEqual(board.intents[0].executor_id, "")
        self.assertIsNone(board.intents[0].claimed_at)
        attempt = board.attempts[0]
        self.assertEqual(attempt.phase, IntentAttemptPhase.INTERRUPTED)
        self.assertIsNotNone(attempt.finished_at)
        self.assertTrue(attempt.error)

    def test_unknown_resume_normalization(self):
        record = new_record("run-1", 1, RecordType.RUN_RESUMED, at(1), {"head_seq": 1, "normalizations": ["unknown"], "at": at(1)}, MANIFEST_DIGEST)
        with self.assertRaises(HarnessError):
            new_board("run-1").apply(record)


# --- graph proofs -------------------------------------------------------------


class ProofTests(unittest.TestCase):
    def test_goal_met_accepts_confirmed_provenance(self):
        art = artifact()
        records = _proof_records(art, [(RecordType.GOAL_MET, {"goal_id": "goal", "evidence_id": "claim-1", "at": at(1)})])
        board = new_board("run-1")
        board.apply_all(chain(records))
        self.assertTrue(board.goals_met())
        self.assertEqual(len(board.proven_artifacts()), 1)

    def test_goal_met_rejects_non_evidence_source(self):
        art = artifact()
        cases = {
            "origin fact": "origin",
            "intent": "intent-1",
            "goal itself": "goal",
        }
        for name, source in cases.items():
            with self.subTest(name):
                records = _proof_records(art, [(RecordType.GOAL_MET, {"goal_id": "goal", "evidence_id": source, "at": at(1)})])
                with self.assertRaises(HarnessError):
                    new_board("run-1").apply_all(chain(records))

    def test_goal_met_rejects_provenance_less_evidence(self):
        board = Board(
            run_id="run-1",
            claims=[Claim(id="claim-1", run_id="run-1", task_id="task-1", kind=ClaimKind.FINDING, description="found", created_at=at(1))],
            nodes=[
                _node("goal", NodeKind.GOAL, NodeState.OPEN, "goal"),
                _node("claim-1", NodeKind.FINDING, NodeState.CONFIRMED, "claim-1"),
            ],
        )
        with self.assertRaises(HarnessError):
            board._mark_goal_met({"goal_id": "goal", "evidence_id": "claim-1", "at": at(1)})

    def test_goal_met_requires_confirmed_evidence(self):
        art = artifact()
        records = valid_records(art) + [
            (RecordType.NODE_CREATED, {"node": dd(_node("origin", NodeKind.FACT, NodeState.CONFIRMED, "origin"))}),
            (RecordType.NODE_CREATED, {"node": dd(_node("goal", NodeKind.GOAL, NodeState.OPEN, "goal"))}),
            (RecordType.NODE_CREATED, {"node": dd(_node("intent-1", NodeKind.INTENT, NodeState.DONE))}),
            (RecordType.NODE_CREATED, {"node": dd(_node("claim-1", NodeKind.FINDING, NodeState.CANDIDATE, "claim-1"))}),
            (RecordType.GOAL_MET, {"goal_id": "goal", "evidence_id": "claim-1", "at": at(1)}),
        ]
        with self.assertRaises(HarnessError):
            new_board("run-1").apply_all(chain(records))

    def test_direct_proves_edge_injection_rejected(self):
        art = artifact()
        for source in ("origin", "goal"):
            with self.subTest(source):
                nodes = [
                    (RecordType.NODE_CREATED, {"node": dd(_node("origin", NodeKind.FACT, NodeState.CONFIRMED, "origin"))}),
                    (RecordType.NODE_CREATED, {"node": dd(_node("goal", NodeKind.GOAL, NodeState.OPEN, "goal"))}),
                    (RecordType.NODE_CREATED, {"node": dd(_node("claim-1", NodeKind.FINDING, NodeState.CONFIRMED, "claim-1"))}),
                    (RecordType.EDGE_CREATED, {"edge": {"run_id": "run-1", "from": source, "rel": EdgeRel.PROVES, "to": "goal", "created_at": at(1)}}),
                ]
                with self.assertRaises(HarnessError):
                    new_board("run-1").apply_all(chain(valid_records(art) + nodes))

    def test_goals_met_requires_valid_proves_edge(self):
        board = Board(
            run_id="run-1",
            claims=[
                Claim(id="claim-1", run_id="run-1", task_id="task-1", kind=ClaimKind.FINDING, description="found", observation_ids=["obs-1"], created_at=at(1)),
                _claim("origin", ClaimKind.ORIGIN),
            ],
            nodes=[
                Node(id="goal", run_id="run-1", kind=NodeKind.GOAL, state=NodeState.MET, created_at=at(1), updated_at=at(1)),
                _node("origin", NodeKind.FACT, NodeState.CONFIRMED, "origin"),
                _node("claim-1", NodeKind.FINDING, NodeState.CONFIRMED, "claim-1"),
            ],
            edges=[
                # fabricated Edge object, bypassing apply()
                __import__("red_harness.core", fromlist=["Edge"]).Edge(run_id="run-1", from_id="origin", rel=EdgeRel.PROVES, to_id="goal", created_at=at(1))
            ],
        )
        self.assertFalse(board.goals_met())
        board.edges[0] = __import__("red_harness.core", fromlist=["Edge"]).Edge(run_id="run-1", from_id="claim-1", rel=EdgeRel.PROVES, to_id="goal", created_at=at(1))
        self.assertTrue(board.goals_met())

    def test_replay_rejects_invalid_proof_records(self):
        art = artifact()
        cases = {
            "origin-based goal met": (RecordType.GOAL_MET, {"goal_id": "goal", "evidence_id": "origin", "at": at(1)}),
            "self goal met": (RecordType.GOAL_MET, {"goal_id": "goal", "evidence_id": "goal", "at": at(1)}),
            "intent edge": (RecordType.EDGE_CREATED, {"edge": {"run_id": "run-1", "from": "intent-1", "rel": EdgeRel.PROVES, "to": "goal", "created_at": at(1)}}),
        }
        for name, tail in cases.items():
            with self.subTest(name):
                with self.assertRaises(HarnessError):
                    new_board("run-1").apply_all(chain(_proof_records(art, [tail])))

    def test_resume_reopens_intent_nodes(self):
        records = chain(
            [
                (RecordType.CLAIM_CREATED, {"claim": dd(_claim("origin", ClaimKind.ORIGIN))}),
                (RecordType.INTENT_PROPOSED, {"intent": dd(_intent("intent-1", ["origin"]))}),
                (RecordType.INTENT_CLAIMED, {"intent_id": "intent-1", "executor_id": "executor", "at": at(1)}),
                (RecordType.NODE_CREATED, {"node": dd(_node("intent-1", NodeKind.INTENT, NodeState.RUNNING))}),
                (RecordType.RUN_RESUMED, {"head_seq": 4, "normalizations": RESUME_NORMALIZATIONS, "at": at(1)}),
                (RecordType.RUN_RESUMED, {"head_seq": 5, "normalizations": RESUME_NORMALIZATIONS, "at": at(1)}),
            ]
        )
        board = new_board("run-1")
        board.apply_all(records)
        self.assertEqual(board.revision, 5)
        self.assertEqual(board.intents[0].state, IntentState.OPEN)
        _, node = board.find_node("intent-1")
        self.assertEqual(node.state, NodeState.OPEN)

    def test_goal_migration_completes_an_open_intent(self):
        records = chain(
            [
                (RecordType.CLAIM_CREATED, {"claim": dd(_claim("origin", ClaimKind.ORIGIN))}),
                (RecordType.INTENT_PROPOSED, {"intent": dd(_intent("intent-1", ["origin"]))}),
                (RecordType.NODE_CREATED, {"node": dd(_node("origin", NodeKind.FACT, NodeState.CONFIRMED, "origin"))}),
                (RecordType.NODE_CREATED, {"node": dd(_node("intent-1", NodeKind.INTENT, NodeState.OPEN))}),
                (RecordType.INTENT_COMPLETED, {"intent_id": "intent-1", "reason": "goal proven", "at": at(1)}),
            ]
        )
        board = new_board("run-1")
        board.apply_all(records)
        self.assertEqual(board.intents[0].state, IntentState.COMPLETED)

    def test_completed_intent_is_terminal(self):
        records = chain(
            [
                (RecordType.CLAIM_CREATED, {"claim": dd(_claim("origin", ClaimKind.ORIGIN))}),
                (RecordType.INTENT_PROPOSED, {"intent": dd(_intent("intent-1", ["origin"]))}),
                (RecordType.INTENT_COMPLETED, {"intent_id": "intent-1", "reason": "goal proven", "at": at(1)}),
                (RecordType.INTENT_CLAIMED, {"intent_id": "intent-1", "executor_id": "executor", "at": at(1)}),
            ]
        )
        with self.assertRaises(HarnessError):
            new_board("run-1").apply_all(records)

    def test_fact_intent_cycle_is_rejected_at_write_time(self):
        board = Board(run_id="run-1")
        board._add_edge(
            Edge(run_id="run-1", from_id="origin", rel=EdgeRel.DERIVED_FROM, to_id="intent-1", created_at=at(1))
        )
        board._add_edge(
            Edge(run_id="run-1", from_id="intent-1", rel=EdgeRel.YIELDS, to_id="claim-1", created_at=at(1))
        )
        with self.assertRaises(HarnessError):
            board._add_edge(
                Edge(run_id="run-1", from_id="claim-1", rel=EdgeRel.DERIVED_FROM, to_id="intent-1", created_at=at(1))
            )

    def test_front_and_back_edges_must_alternate(self):
        """A DAG that violates alternation is not the Intentest graph.

        ``intent -> intent`` and ``fact -> fact`` edges both form acyclic
        graphs, so the cycle check alone would accept them even though the paper
        defines every path as fact -> intent -> fact.
        """
        board = Board(run_id="run-1")
        board._add_node(Node(id="origin", run_id="run-1", kind=NodeKind.FACT, state=NodeState.CONFIRMED, created_at=at(1)))
        board._add_node(Node(id="intent-1", run_id="run-1", kind=NodeKind.INTENT, state=NodeState.OPEN, created_at=at(1)))
        board._add_node(Node(id="intent-2", run_id="run-1", kind=NodeKind.INTENT, state=NodeState.OPEN, created_at=at(1)))
        board._add_node(Node(id="claim-1", run_id="run-1", kind=NodeKind.FINDING, state=NodeState.CONFIRMED, created_at=at(1)))

        with self.assertRaises(HarnessError) as ctx:
            board._add_edge(
                Edge(run_id="run-1", from_id="intent-1", rel=EdgeRel.DERIVED_FROM, to_id="intent-2", created_at=at(1))
            )
        self.assertIn("not triggered by a fact", str(ctx.exception))

        with self.assertRaises(HarnessError) as ctx:
            board._add_edge(
                Edge(run_id="run-1", from_id="origin", rel=EdgeRel.YIELDS, to_id="claim-1", created_at=at(1))
            )
        self.assertIn("does not start at an Intent", str(ctx.exception))

        with self.assertRaises(HarnessError) as ctx:
            board._add_edge(
                Edge(run_id="run-1", from_id="origin", rel=EdgeRel.DERIVED_FROM, to_id="claim-1", created_at=at(1))
            )
        self.assertIn("does not point at an Intent", str(ctx.exception))

        # The two legal directions still work.
        board._add_edge(
            Edge(run_id="run-1", from_id="origin", rel=EdgeRel.DERIVED_FROM, to_id="intent-1", created_at=at(1))
        )
        board._add_edge(
            Edge(run_id="run-1", from_id="intent-1", rel=EdgeRel.YIELDS, to_id="claim-1", created_at=at(1))
        )
        self.assertEqual(len(board.edges), 2)

    def test_negative_claim_cannot_prove_a_goal(self):
        """A negative finding may trigger an Intent but is not an effect.

        Proving the goal from "nothing was found" reports success without ever
        obtaining the objective, which is exactly the self-report the trust
        boundary exists to refuse.
        """
        board = Board(
            run_id="run-1",
            claims=[
                Claim(
                    id="claim-1",
                    run_id="run-1",
                    task_id="task-1",
                    kind=ClaimKind.NEGATIVE,
                    description="nothing was found",
                    observation_ids=["obs-1"],
                    created_at=at(1),
                ),
                _claim("origin", ClaimKind.ORIGIN),
            ],
            nodes=[
                _node("goal", NodeKind.GOAL, NodeState.OPEN, "goal"),
                _node("origin", NodeKind.FACT, NodeState.CONFIRMED, "origin"),
                _node("claim-1", NodeKind.FACT, NodeState.CONFIRMED, "claim-1"),
            ],
        )
        with self.assertRaises(HarnessError) as ctx:
            board._mark_goal_met({"goal_id": "goal", "evidence_id": "claim-1", "at": at(1)})
        self.assertIn("negative claim", str(ctx.exception))
        self.assertEqual(board._goal_has_valid_proof("goal"), False)


# --- checkpoint ---------------------------------------------------------------


class CheckpointTests(unittest.TestCase):
    def test_checkpoint_digest_and_mismatch(self):
        board = new_board("run-1")
        state = State(run_id="run-1", phase=Phase.QUEUED, head_seq=1, head_hash="c" * 64)
        checkpoint = Checkpoint(schema_version=1, state=state, board=board)
        self.assertEqual(len(checkpoint.digest()), 64)
        bad = Checkpoint(schema_version=1, state=state, board=new_board("run-2"))
        with self.assertRaises(HarnessError):
            bad.validate()

    def test_node_claim_id(self):
        node = _node("claim-1", NodeKind.FINDING, NodeState.CONFIRMED, "claim-1")
        self.assertEqual(node_claim_id(node), "claim-1")
        self.assertEqual(node_claim_id(Node(id="x", run_id="r", kind=NodeKind.HINT, state=NodeState.ACTIVE, created_at=at(1))), "")
        raw = Node(id="y", run_id="r", kind=NodeKind.HINT, state=NodeState.ACTIVE, created_at=at(1), payload=canonical_json({"claim_id": "abc"}))
        self.assertEqual(node_claim_id(raw), "abc")


if __name__ == "__main__":
    unittest.main()

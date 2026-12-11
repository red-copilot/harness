"""Board projection and the JSON decoders that rebuild it."""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Optional

from ..core import (
    Artifact,
    Claim,
    ClaimKind,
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
    State,
    Usage,
    _blank,
    _utc,
    validate_claim,
    validate_intent,
    validate_intent_transition,
    validate_node_transition,
    validate_observation,
)
from .records import (
    NORMALIZE_ATTEMPTS_INTERRUPTED,
    NORMALIZE_INTENTS_REOPENED,
    Record,
    RecordType,
    decode_record,
)

__all__ = [
    "Board",
    "new_board",
    "node_claim_id",
]


@dataclass
class Board:
    """Deterministic projection of a Run journal. Revision increments once per
    board-changing record. Non-board records are valid replay input and leave
    the board unchanged."""

    run_id: str
    revision: int = 0
    claims: list[Claim] = field(default_factory=list)
    intents: list[Intent] = field(default_factory=list)
    attempts: list[IntentAttempt] = field(default_factory=list)
    observations: list[Observation] = field(default_factory=list)
    artifacts: list[Artifact] = field(default_factory=list)
    nodes: list[Node] = field(default_factory=list)
    edges: list[Edge] = field(default_factory=list)

    def apply(self, record: Record) -> None:
        if record.run_id != self.run_id:
            raise HarnessError(
                f"record run_id {record.run_id!r} does not match board {self.run_id!r}"
            )
        payload = decode_record(record)
        typ = record.type
        if typ == RecordType.CLAIM_CREATED:
            self._add_claim(_claim_from(payload["claim"]))
        elif typ == RecordType.INTENT_PROPOSED:
            self._add_intent(_intent_from(payload["intent"]))
        elif typ == RecordType.INTENT_DENIED:
            return  # audit fact, never board state
        elif typ == RecordType.INTENT_CLAIMED:
            self._claim_intent(payload)
        elif typ == RecordType.INTENT_CONCLUDED:
            self._conclude_intent(payload)
        elif typ == RecordType.INTENT_COMPLETED:
            self._complete_intent(payload)
        elif typ == RecordType.INTENT_ABANDONED:
            self._abandon_intent(payload)
        elif typ == RecordType.INTENT_REOPENED:
            self._reopen_intent(payload)
        elif typ == RecordType.ATTEMPT_STARTED:
            self._add_attempt(_attempt_from(payload["attempt"]))
        elif typ == RecordType.ATTEMPT_CONCLUDED:
            self._update_attempt(payload["attempt_id"], IntentAttemptPhase.CONCLUDED, payload.get("conclusion", ""), "", payload["at"])
        elif typ == RecordType.ATTEMPT_FAILED:
            self._update_attempt(payload["attempt_id"], IntentAttemptPhase.FAILED, "", payload.get("error", ""), payload["at"])
        elif typ == RecordType.ATTEMPT_CANCELLED:
            self._update_attempt(payload["attempt_id"], IntentAttemptPhase.CANCELLED, "", "", payload["at"])
        elif typ == RecordType.ATTEMPT_TIMED_OUT:
            self._update_attempt(payload["attempt_id"], IntentAttemptPhase.TIMED_OUT, "", "", payload["at"])
        elif typ == RecordType.OBSERVATION_CREATED:
            self._add_observation(_observation_from(payload["observation"]))
        elif typ == RecordType.ARTIFACT_STORED:
            self._add_artifact(_artifact_from(payload["artifact"]))
        elif typ == RecordType.NODE_CREATED:
            self._add_node(_node_from(payload["node"]))
        elif typ == RecordType.NODE_STATE_CHANGED:
            self._update_node_state(payload)
        elif typ == RecordType.EDGE_CREATED:
            self._add_edge(_edge_from(payload["edge"]))
        elif typ == RecordType.GOAL_MET:
            self._mark_goal_met(payload)
        elif typ == RecordType.RUN_RESUMED:
            self._normalize_resume(payload.get("normalizations") or [], payload["at"])
        else:
            return

    def apply_all(self, records: list[Record]) -> None:
        for record in records:
            self.apply(record)
        self.validate()

    # -- entity coercion helpers ------------------------------------------------

    def _find(self, items, key: str, value: str):
        for i, item in enumerate(items):
            if getattr(item, key) == value:
                return i, item
        return -1, None

    def find_node(self, id_: str) -> tuple[int, Optional[Node]]:
        return self._find(self.nodes, "id", id_)

    def find_claim(self, id_: str) -> tuple[int, Optional[Claim]]:
        return self._find(self.claims, "id", id_)

    def find_intent(self, id_: str) -> tuple[int, Optional[Intent]]:
        return self._find(self.intents, "id", id_)

    def find_attempt(self, id_: str) -> tuple[int, Optional[IntentAttempt]]:
        return self._find(self.attempts, "id", id_)

    def find_observation(self, id_: str) -> tuple[int, Optional[Observation]]:
        return self._find(self.observations, "id", id_)

    # -- adders -----------------------------------------------------------------

    def _add_claim(self, claim: Claim) -> None:
        validate_claim(claim)
        if self._find(self.claims, "id", claim.id)[1] is not None:
            raise HarnessError(f"duplicate claim id {claim.id!r}")
        self.claims.append(claim)
        self.revision += 1

    def _add_intent(self, intent: Intent) -> None:
        validate_intent(intent)
        if self._find(self.intents, "id", intent.id)[1] is not None:
            raise HarnessError(f"duplicate intent id {intent.id!r}")
        self.intents.append(intent)
        self.revision += 1

    def _claim_intent(self, p: dict) -> None:
        i, intent = self.find_intent(p["intent_id"])
        if intent is None:
            raise HarnessError(f"intent {p['intent_id']!r} not found")
        if intent.state != IntentState.OPEN:
            raise HarnessError(f"intent {intent.id!r} is {intent.state}, not open")
        if _blank(p.get("executor_id")):
            raise HarnessError("intent claim requires executor_id")
        intent.state = IntentState.CLAIMED
        intent.executor_id = p["executor_id"]
        intent.claimed_at = _dt(p["at"])
        self.revision += 1

    def _conclude_intent(self, p: dict) -> None:
        i, intent = self.find_intent(p["intent_id"])
        if intent is None:
            raise HarnessError(f"intent {p['intent_id']!r} not found")
        if intent.state != IntentState.CLAIMED:
            raise HarnessError(f"intent {intent.id!r} is {intent.state}, not claimed")
        if self.find_claim(p["result_claim_id"])[1] is None:
            raise HarnessError(f"result claim {p['result_claim_id']!r} not found")
        intent.state = IntentState.CONCLUDED
        intent.result_claim_id = p["result_claim_id"]
        intent.concluded_at = _dt(p["at"])
        self.revision += 1

    def _complete_intent(self, p: dict) -> None:
        """Goal-driven terminal transition: stop scheduling this Intent.

        Intentest migrates every unfinished Intent to COMPLETED once the goal is
        hit. A concluded Intent keeps its result claim; an open/claimed one is
        closed without inventing evidence.
        """
        i, intent = self.find_intent(p["intent_id"])
        if intent is None:
            raise HarnessError(f"intent {p['intent_id']!r} not found")
        validate_intent_transition(intent.state, IntentState.COMPLETED)
        intent.state = IntentState.COMPLETED
        intent.error = p.get("reason", "")
        self.revision += 1

    def _abandon_intent(self, p: dict) -> None:
        i, intent = self.find_intent(p["intent_id"])
        if intent is None:
            raise HarnessError(f"intent {p['intent_id']!r} not found")
        if intent.state not in (IntentState.OPEN, IntentState.CLAIMED):
            raise HarnessError(f"intent {intent.id!r} is {intent.state} and cannot be abandoned")
        intent.state = IntentState.ABANDONED
        intent.error = p["reason"]
        self.revision += 1

    def _reopen_intent(self, p: dict) -> None:
        i, intent = self.find_intent(p["intent_id"])
        if intent is None:
            raise HarnessError(f"intent {p['intent_id']!r} not found")
        if intent.state != IntentState.CLAIMED:
            raise HarnessError(f"intent {intent.id!r} is {intent.state}, not claimed")
        intent.state = IntentState.OPEN
        intent.executor_id = ""
        intent.claimed_at = None
        self.revision += 1

    def _add_attempt(self, attempt: IntentAttempt) -> None:
        attempt.validate()
        if self.find_attempt(attempt.id)[1] is not None:
            raise HarnessError(f"duplicate attempt id {attempt.id!r}")
        self.attempts.append(attempt)
        self.revision += 1

    def _update_attempt(self, id_: str, phase: str, conclusion: str, failure: str, at: datetime) -> None:
        i, attempt = self.find_attempt(id_)
        if attempt is None:
            raise HarnessError(f"attempt {id_!r} not found")
        if attempt.phase != IntentAttemptPhase.RUNNING:
            raise HarnessError(f"attempt {id_!r} is {attempt.phase}, not running")
        attempt.phase = phase
        attempt.conclusion = conclusion
        attempt.error = failure
        attempt.finished_at = _dt(at)
        self.revision += 1

    def _add_observation(self, observation: Observation) -> None:
        validate_observation(observation)
        if self.find_observation(observation.id)[1] is not None:
            raise HarnessError(f"duplicate observation id {observation.id!r}")
        self.observations.append(observation)
        self.revision += 1

    def _add_artifact(self, artifact: Artifact) -> None:
        _validate_artifact(artifact)
        for existing in self.artifacts:
            if existing.id == artifact.id and existing.attempt_id == artifact.attempt_id and existing.name == artifact.name:
                raise HarnessError(
                    f"duplicate artifact {artifact.name!r} for attempt {artifact.attempt_id!r}"
                )
        self.artifacts.append(artifact)
        self.revision += 1

    def _add_node(self, node: Node) -> None:
        node.validate()
        if node.run_id != self.run_id:
            raise HarnessError(
                f"node {node.id!r} run_id {node.run_id!r} does not match board {self.run_id!r}"
            )
        if self.find_node(node.id)[1] is not None:
            raise HarnessError(f"duplicate node id {node.id!r}")
        self.nodes.append(node)
        self.revision += 1

    def _update_node_state(self, p: dict) -> None:
        i, node = self.find_node(p["node_id"])
        if node is None:
            raise HarnessError(f"node {p['node_id']!r} not found")
        if node.state != p["from"]:
            raise HarnessError(f"node {node.id!r} is {node.state}, not {p['from']}")
        validate_node_transition(node.kind, p["from"], p["to"])
        node.state = p["to"]
        node.updated_at = _dt(p["at"])
        if p.get("reason"):
            node.reason = p["reason"]
        self.revision += 1

    def _add_edge(self, edge: Edge) -> None:
        edge.validate()
        if edge.run_id != self.run_id:
            raise HarnessError(
                f"edge run_id {edge.run_id!r} does not match board {self.run_id!r}"
            )
        if edge.rel == EdgeRel.PROVES:
            self._validate_proves_edge(edge)
        if edge.rel in (EdgeRel.DERIVED_FROM, EdgeRel.YIELDS):
            direction = self._front_back_direction_error(edge)
            if direction:
                raise HarnessError(direction)
            cycle = self._cycle_with(edge)
            if cycle:
                raise HarnessError(
                    "fact-intent graph would contain a cycle: " + " -> ".join(cycle)
                )
        if self._has_edge(edge.from_id, edge.rel, edge.to_id):
            return
        self.edges.append(edge)
        self.revision += 1

    def _front_back_direction_error(self, candidate: Edge) -> str:
        """Reject a front/back edge whose endpoints break alternation.

        Intentest's paths alternate fact and intent. A ``derived_from`` edge is
        a front edge (fact -> intent) and a ``yields`` edge is a back edge
        (intent -> fact). Without this check the graph could hold
        ``intent -> intent`` or ``fact -> fact`` edges, which still form a DAG
        and pass the cycle test while describing a topology the paper does not
        define. Missing endpoints are allowed here: the writer validates what it
        can see, and a replayed record whose node arrives later must not be
        rejected as long as the direction is valid.
        """
        _index, source = self.find_node(candidate.from_id)
        _index, target = self.find_node(candidate.to_id)
        if candidate.rel == EdgeRel.DERIVED_FROM:
            if target is not None and target.kind != NodeKind.INTENT:
                return (
                    f"derived_from edge {candidate.from_id!r} -> {candidate.to_id!r} "
                    "does not point at an Intent"
                )
            if source is not None and source.kind not in (NodeKind.FACT, NodeKind.FINDING):
                return (
                    f"derived_from edge {candidate.from_id!r} -> {candidate.to_id!r} "
                    "is not triggered by a fact"
                )
            return ""
        if source is not None and source.kind != NodeKind.INTENT:
            return (
                f"yields edge {candidate.from_id!r} -> {candidate.to_id!r} "
                "does not start at an Intent"
            )
        if target is not None and target.kind not in (NodeKind.FACT, NodeKind.FINDING):
            return (
                f"yields edge {candidate.from_id!r} -> {candidate.to_id!r} "
                "does not produce a fact"
            )
        return ""

    def _cycle_with(self, candidate: Edge) -> list[str]:
        """Return the cycle a front/back edge would close, or ``[]``.

        Intentest's graph is a DAG whose paths alternate fact/intent. Writing an
        edge that closes a loop would let a later turn justify an Intent with a
        fact that same Intent produced, so the single writer refuses it.
        """
        adjacency: dict[str, list[str]] = {}
        for edge in self.edges:
            if edge.rel in (EdgeRel.DERIVED_FROM, EdgeRel.YIELDS):
                adjacency.setdefault(edge.from_id, []).append(edge.to_id)
        # Path from candidate.to -> candidate.from means a cycle.
        stack: list[tuple[str, list[str]]] = [(candidate.to_id, [candidate.to_id])]
        seen: set[str] = set()
        while stack:
            node, path = stack.pop()
            if node == candidate.from_id:
                return [candidate.from_id] + path
            if node in seen:
                continue
            seen.add(node)
            for nxt in adjacency.get(node, ()):
                stack.append((nxt, path + [nxt]))
        return []

    def _has_edge(self, from_id: str, rel: str, to_id: str) -> bool:
        return any(e.from_id == from_id and e.rel == rel and e.to_id == to_id for e in self.edges)

    def _add_edge_no_revision(self, edge: Edge) -> None:
        if not self._has_edge(edge.from_id, edge.rel, edge.to_id):
            self.edges.append(edge)

    def _mark_goal_met(self, p: dict) -> None:
        goal_index, goal = self.find_node(p["goal_id"])
        if goal is None:
            raise HarnessError(f"goal {p['goal_id']!r} not found")
        if goal.kind != NodeKind.GOAL:
            raise HarnessError(f"node {p['goal_id']!r} is {goal.kind}, not a goal")
        if goal.state != NodeState.OPEN:
            raise HarnessError(f"goal {p['goal_id']!r} is {goal.state}, not open")
        if p["evidence_id"] == p["goal_id"]:
            raise HarnessError(f"goal {p['goal_id']!r} cannot prove itself")
        _, evidence = self.find_node(p["evidence_id"])
        if evidence is None:
            raise HarnessError(f"evidence node {p['evidence_id']!r} not found")
        self._validate_evidence_node(evidence)
        at = _dt(p["at"])
        goal.state = NodeState.MET
        goal.updated_at = at
        if p.get("reason"):
            goal.reason = p["reason"]
        self._add_edge_no_revision(
            Edge(run_id=self.run_id, from_id=p["evidence_id"], rel=EdgeRel.PROVES, to_id=p["goal_id"], created_at=at)
        )
        self.revision += 1

    def goals_met(self) -> bool:
        found = False
        for node in self.nodes:
            if node.kind != NodeKind.GOAL:
                continue
            found = True
            if node.state != NodeState.MET or not self._goal_has_valid_proof(node.id):
                return False
        return found

    def proven_artifacts(self) -> list[Artifact]:
        by_id = {a.id: a for a in self.artifacts}
        observations = {o.id: o for o in self.observations}
        seen: set[str] = set()
        out: list[Artifact] = []

        def add(artifact: Artifact) -> None:
            key = artifact.sha256 or artifact.id
            if not key or key in seen:
                return
            seen.add(key)
            out.append(artifact)

        for edge in self.edges:
            if edge.rel != EdgeRel.PROVES:
                continue
            try:
                self._validate_proves_edge(edge)
            except HarnessError:
                continue
            _, source = self.find_node(edge.from_id)
            if source is None:
                continue
            claim_id = node_claim_id(source)
            if not claim_id:
                continue
            _, claim = self.find_claim(claim_id)
            if claim is None:
                continue
            for artifact_id in claim.artifact_ids:
                artifact = by_id.get(artifact_id)
                if artifact is not None:
                    add(artifact)
            for observation_id in claim.observation_ids:
                observation = observations.get(observation_id)
                if observation is None:
                    continue
                for artifact in observation.evidence:
                    add(artifact)
        return out

    def _validate_evidence_node(self, node: Node) -> None:
        if node.kind not in (NodeKind.FACT, NodeKind.FINDING):
            raise HarnessError(
                f"evidence node {node.id!r} is a {node.kind} node; a proof must cite a fact or finding"
            )
        if node.state != NodeState.CONFIRMED:
            raise HarnessError(f"evidence node {node.id!r} is {node.state}, not confirmed")
        claim_id = node_claim_id(node)
        if not claim_id:
            raise HarnessError(f"evidence node {node.id!r} records no claim provenance")
        _, claim = self.find_claim(claim_id)
        if claim is None:
            raise HarnessError(f"evidence node {node.id!r} references missing claim {claim_id!r}")
        if not ClaimKind.requires_evidence(claim.kind):
            raise HarnessError(
                f"evidence node {node.id!r} is backed by a {claim.kind} claim, which requires no evidence"
            )
        if claim.kind == ClaimKind.NEGATIVE:
            # A negative claim is a real, verified observation ("the endpoint
            # is absent"), which is why it stays a confirmed fact that can
            # trigger further exploration. It is not an effect: proving a goal
            # from "nothing was found" is how a Run reports success without
            # ever obtaining the objective, so the proving edge refuses it.
            raise HarnessError(
                f"evidence node {node.id!r} is backed by a negative claim; "
                "a negative finding can trigger an Intent but cannot prove a goal"
            )
        if not claim.observation_ids and not claim.artifact_ids:
            raise HarnessError(f"evidence node {node.id!r} records no observation or artifact")

    def _validate_proves_edge(self, edge: Edge) -> None:
        if edge.rel != EdgeRel.PROVES:
            raise HarnessError(f"edge relation {edge.rel!r} is not {EdgeRel.PROVES}")
        if edge.from_id == edge.to_id:
            raise HarnessError(f"proves edge {edge.from_id!r} cannot prove itself")
        _, source = self.find_node(edge.from_id)
        if source is None:
            raise HarnessError(f"proves edge references missing source node {edge.from_id!r}")
        _, target = self.find_node(edge.to_id)
        if target is None:
            raise HarnessError(f"proves edge references missing goal node {edge.to_id!r}")
        if target.kind != NodeKind.GOAL:
            raise HarnessError(f"proves edge target {edge.to_id!r} is a {target.kind} node, not a goal")
        self._validate_evidence_node(source)

    def _goal_has_valid_proof(self, goal_id: str) -> bool:
        for edge in self.edges:
            if edge.rel != EdgeRel.PROVES or edge.to_id != goal_id:
                continue
            try:
                self._validate_proves_edge(edge)
            except HarnessError:
                continue
            return True
        return False

    def _normalize_resume(self, normalizations: list[str], at: datetime) -> None:
        changed = False
        for normalization in normalizations:
            if normalization == NORMALIZE_ATTEMPTS_INTERRUPTED:
                for attempt in self.attempts:
                    if attempt.phase != IntentAttemptPhase.RUNNING:
                        continue
                    attempt.phase = IntentAttemptPhase.INTERRUPTED
                    if not attempt.error:
                        attempt.error = "interrupted by resume"
                    attempt.finished_at = _dt(at)
                    changed = True
            elif normalization == NORMALIZE_INTENTS_REOPENED:
                for intent in self.intents:
                    if intent.state != IntentState.CLAIMED:
                        continue
                    intent.state = IntentState.OPEN
                    intent.executor_id = ""
                    intent.claimed_at = None
                    node_index, node = self.find_node(intent.id)
                    if node is not None and node.kind == NodeKind.INTENT and node.state == NodeState.RUNNING:
                        node.state = NodeState.OPEN
                        node.updated_at = _dt(at)
                    changed = True
            else:
                raise HarnessError(f"unknown resume normalization {normalization!r}")
        if changed:
            self.revision += 1

    def has_artifact(self, id_: str, attempt_id: str) -> bool:
        return any(a.id == id_ and a.attempt_id == attempt_id for a in self.artifacts)

    def validate(self) -> None:
        if _blank(self.run_id):
            raise HarnessError("board run_id is required")
        claims: dict[str, Claim] = {}
        for claim in self.claims:
            validate_claim(claim)
            if claim.run_id != self.run_id:
                raise HarnessError(f"claim {claim.id!r} run_id {claim.run_id!r} does not match board {self.run_id!r}")
            if claim.id in claims:
                raise HarnessError(f"duplicate claim id {claim.id!r}")
            claims[claim.id] = claim
        intents: dict[str, Intent] = {}
        for intent in self.intents:
            validate_intent(intent)
            if intent.run_id != self.run_id:
                raise HarnessError(f"intent {intent.id!r} run_id {intent.run_id!r} does not match board {self.run_id!r}")
            if intent.id in intents:
                raise HarnessError(f"duplicate intent id {intent.id!r}")
            for claim_id in intent.from_claim_ids:
                if claim_id not in claims:
                    raise HarnessError(f"intent {intent.id!r} references missing claim {claim_id!r}")
            if intent.state in (IntentState.CLAIMED, IntentState.CONCLUDED):
                if _blank(intent.executor_id):
                    raise HarnessError(f"intent {intent.id!r} has no executor")
                if intent.claimed_at is None:
                    raise HarnessError(f"intent {intent.id!r} has no claimed_at")
            if intent.state == IntentState.CONCLUDED:
                if intent.concluded_at is None:
                    raise HarnessError(f"intent {intent.id!r} has no concluded_at")
                if intent.result_claim_id not in claims:
                    raise HarnessError(f"intent {intent.id!r} references missing result claim {intent.result_claim_id!r}")
            intents[intent.id] = intent
        attempts: dict[str, IntentAttempt] = {}
        for attempt in self.attempts:
            attempt.validate()
            if attempt.run_id != self.run_id:
                raise HarnessError(f"attempt {attempt.id!r} run_id {attempt.run_id!r} does not match board {self.run_id!r}")
            if attempt.id in attempts:
                raise HarnessError(f"duplicate attempt id {attempt.id!r}")
            if attempt.intent_id not in intents:
                raise HarnessError(f"attempt {attempt.id!r} references missing intent {attempt.intent_id!r}")
            if attempt.phase == IntentAttemptPhase.RUNNING:
                if attempt.finished_at is not None:
                    raise HarnessError(f"running attempt {attempt.id!r} has finished_at")
            elif attempt.finished_at is None:
                raise HarnessError(f"finished attempt {attempt.id!r} has no finished_at")
            attempts[attempt.id] = attempt
        observations: dict[str, Observation] = {}
        for observation in self.observations:
            validate_observation(observation)
            if observation.run_id != self.run_id:
                raise HarnessError(f"observation {observation.id!r} run_id {observation.run_id!r} does not match board {self.run_id!r}")
            if observation.id in observations:
                raise HarnessError(f"duplicate observation id {observation.id!r}")
            if observation.intent_id not in intents:
                raise HarnessError(f"observation {observation.id!r} references missing intent {observation.intent_id!r}")
            attempt = attempts.get(observation.attempt_id)
            if attempt is None:
                raise HarnessError(f"observation {observation.id!r} references missing attempt {observation.attempt_id!r}")
            if attempt.intent_id != observation.intent_id:
                raise HarnessError(
                    f"observation {observation.id!r} intent {observation.intent_id!r} does not match attempt intent {attempt.intent_id!r}"
                )
            observations[observation.id] = observation
        artifacts: dict[str, Artifact] = {}
        artifact_keys: set[str] = set()
        for artifact in self.artifacts:
            _validate_artifact(artifact)
            if artifact.run_id != self.run_id:
                raise HarnessError(f"artifact {artifact.id!r} run_id {artifact.run_id!r} does not match board {self.run_id!r}")
            key = artifact.id + "\x00" + artifact.attempt_id + "\x00" + artifact.name
            if key in artifact_keys:
                raise HarnessError(f"duplicate artifact {artifact.name!r} for attempt {artifact.attempt_id!r}")
            artifact_keys.add(key)
            artifacts[artifact.id] = artifact
        for claim in self.claims:
            if claim.source_intent_id and claim.source_intent_id not in intents:
                raise HarnessError(f"claim {claim.id!r} references missing source intent {claim.source_intent_id!r}")
            for observation_id in claim.observation_ids:
                if observation_id not in observations:
                    raise HarnessError(f"claim {claim.id!r} references missing observation {observation_id!r}")
            for artifact_id in claim.artifact_ids:
                if artifact_id not in artifacts:
                    raise HarnessError(f"claim {claim.id!r} references missing artifact {artifact_id!r}")
        for observation in self.observations:
            for artifact in observation.evidence:
                if not self.has_artifact(artifact.id, observation.attempt_id):
                    raise HarnessError(
                        f"observation {observation.id!r} references missing artifact {artifact.id!r} for attempt {observation.attempt_id!r}"
                    )
        nodes: dict[str, Node] = {}
        for node in self.nodes:
            node.validate()
            if node.run_id != self.run_id:
                raise HarnessError(f"node {node.id!r} run_id {node.run_id!r} does not match board {self.run_id!r}")
            if node.id in nodes:
                raise HarnessError(f"duplicate node id {node.id!r}")
            nodes[node.id] = node
        edges: set[str] = set()
        for edge in self.edges:
            edge.validate()
            if edge.run_id != self.run_id:
                raise HarnessError(f"edge run_id {edge.run_id!r} does not match board {self.run_id!r}")
            if edge.from_id not in nodes:
                raise HarnessError(f"edge references missing node {edge.from_id!r}")
            if edge.to_id not in nodes:
                raise HarnessError(f"edge references missing node {edge.to_id!r}")
            key = edge.from_id + "\x00" + edge.rel + "\x00" + edge.to_id
            if key in edges:
                raise HarnessError(f"duplicate edge {edge.from_id!r} -{edge.rel}-> {edge.to_id!r}")
            if edge.rel == EdgeRel.PROVES:
                self._validate_proves_edge(edge)
            edges.add(key)

    def to_dict(self) -> dict[str, Any]:
        data: dict[str, Any] = {"run_id": self.run_id, "revision": self.revision}
        for key, value in (
            ("claims", self.claims),
            ("intents", self.intents),
            ("attempts", self.attempts),
            ("observations", self.observations),
            ("artifacts", self.artifacts),
            ("nodes", self.nodes),
            ("edges", self.edges),
        ):
            if value:
                data[key] = value
        return data


def new_board(run_id: str) -> Board:
    return Board(run_id=run_id)


def node_claim_id(node: Node) -> str:
    """The claim id a node's payload names, if any. Payloads are opaque."""
    payload = node.payload
    if isinstance(payload, (bytes, str)):
        import json as _json

        raw = payload.decode() if isinstance(payload, bytes) else payload
        try:
            payload = _json.loads(raw)
        except (ValueError, UnicodeError):
            return ""
    if isinstance(payload, dict):
        claim_id = payload.get("claim_id")
        if isinstance(claim_id, str):
            return claim_id
    return ""


def _validate_artifact(artifact: Artifact) -> None:
    if _blank(artifact.id) or _blank(artifact.run_id) or _blank(artifact.attempt_id) or _blank(artifact.name):
        raise HarnessError("artifact id, run_id, attempt_id and name are required")
    if len(artifact.sha256) != 64:
        raise HarnessError(f"artifact {artifact.id!r} sha256 must be 64 hex characters")
    if artifact.id != artifact.sha256:
        raise HarnessError(f"artifact {artifact.id!r} id does not match content hash {artifact.sha256!r}")
    if artifact.size < 0:
        raise HarnessError(f"artifact {artifact.id!r} size must not be negative")


def _dt(value: Any) -> Optional[datetime]:
    if value is None:
        return None
    if isinstance(value, datetime):
        return _utc(value)
    text = str(value)
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    return _utc(datetime.fromisoformat(text))


def _claim_from(data: dict) -> Claim:
    return Claim(
        id=data["id"],
        run_id=data["run_id"],
        task_id=data["task_id"],
        kind=data["kind"],
        description=data["description"],
        source_intent_id=data.get("source_intent_id", ""),
        observation_ids=list(data.get("observation_ids") or []),
        artifact_ids=list(data.get("artifact_ids") or []),
        created_at=_dt(data.get("created_at")),
    )


def _intent_from(data: dict) -> Intent:
    return Intent(
        id=data["id"],
        run_id=data["run_id"],
        from_claim_ids=list(data.get("from_claim_ids") or []),
        description=data["description"],
        state=data["state"],
        class_=data.get("class", ""),
        target=data.get("target", ""),
        executor_id=data.get("executor_id", ""),
        attempt_ids=list(data.get("attempt_ids") or []),
        result_claim_id=data.get("result_claim_id", ""),
        created_at=_dt(data.get("created_at")),
        claimed_at=_dt(data.get("claimed_at")),
        concluded_at=_dt(data.get("concluded_at")),
        error=data.get("error", ""),
    )


def _attempt_from(data: dict) -> IntentAttempt:
    return IntentAttempt(
        id=data["id"],
        run_id=data["run_id"],
        intent_id=data["intent_id"],
        session_id=data["session_id"],
        phase=data["phase"],
        started_at=_dt(data.get("started_at")),
        conclusion=data.get("conclusion", ""),
        finished_at=_dt(data.get("finished_at")),
        error=data.get("error", ""),
    )


def _artifact_from(data: dict) -> Artifact:
    return Artifact(
        id=data["id"],
        run_id=data.get("run_id", ""),
        attempt_id=data.get("attempt_id", ""),
        session_id=data.get("session_id", ""),
        name=data.get("name", ""),
        media_type=data.get("media_type", ""),
        size=int(data.get("size", 0)),
        sha256=data.get("sha256", ""),
        redacted=bool(data.get("redacted", False)),
        created_at=_dt(data.get("created_at")),
    )


def _observation_from(data: dict) -> Observation:
    from ..core import Fact

    facts = [
        Fact(
            kind=f["kind"],
            subject=f["subject"],
            predicate=f["predicate"],
            value=f["value"],
            source=f.get("source", ""),
            confidence=float(f.get("confidence", 0.0)),
            taint=f.get("taint", ""),
            observation_id=f.get("observation_id", ""),
            artifact_ids=list(f.get("artifact_ids") or []),
        )
        for f in data.get("facts") or []
    ]
    return Observation(
        id=data["id"],
        run_id=data["run_id"],
        intent_id=data["intent_id"],
        attempt_id=data["attempt_id"],
        kind=data["kind"],
        summary=data.get("summary", ""),
        target=data["target"],
        evidence=[_artifact_from(a) for a in data.get("evidence") or []],
        created_at=_dt(data.get("created_at")),
        facts=facts,
    )


def _node_from(data: dict) -> Node:
    return Node(
        id=data["id"],
        run_id=data["run_id"],
        kind=data["kind"],
        state=data["state"],
        created_at=_dt(data.get("created_at")),
        updated_at=_dt(data.get("updated_at")),
        priority=int(data.get("priority", 0)),
        payload=data.get("payload"),
        source_intent_id=data.get("source_intent_id", ""),
        reason=data.get("reason", ""),
    )


def _edge_from(data: dict) -> Edge:
    return Edge(
        run_id=data["run_id"],
        from_id=data["from"],
        rel=data["rel"],
        to_id=data["to"],
        created_at=_dt(data.get("created_at")),
    )


def _state_from(data: dict) -> State:
    usage = Usage(**data["usage"]) if data.get("usage") else Usage()
    return State(
        run_id=data["run_id"],
        phase=data["phase"],
        outcome=data.get("outcome", ""),
        head_seq=int(data.get("head_seq", 0)),
        head_hash=data.get("head_hash", ""),
        board_revision=int(data.get("board_revision", 0)),
        usage=usage,
        goal_candidate=bool(data.get("goal_candidate", False)),
        non_growth_rounds=int(data.get("non_growth_rounds", 0)),
        reason_failures=int(data.get("reason_failures", 0)),
        stagnated=bool(data.get("stagnated", False)),
        started_at=_dt(data.get("started_at")),
        finished_at=_dt(data.get("finished_at")),
        error=data.get("error", ""),
    )


def _board_from(data: dict) -> Board:
    return Board(
        run_id=data["run_id"],
        revision=int(data.get("revision", 0)),
        claims=[_claim_from(c) for c in data.get("claims") or []],
        intents=[_intent_from(i) for i in data.get("intents") or []],
        attempts=[_attempt_from(a) for a in data.get("attempts") or []],
        observations=[_observation_from(o) for o in data.get("observations") or []],
        artifacts=[_artifact_from(a) for a in data.get("artifacts") or []],
        nodes=[_node_from(n) for n in data.get("nodes") or []],
        edges=[_edge_from(e) for e in data.get("edges") or []],
    )

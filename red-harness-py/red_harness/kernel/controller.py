"""The Run controller: the single writer that advances one Run's lifecycle.

Python port of ``engine/kernel/controller.go`` (with ``run.go``'s
``activeSlot``/``attemptResult``/``reasonResult`` folded in). Only the
controller thread advances the lifecycle. Attempt and Reason turns run in their
own threads and deliver results through one bounded :class:`queue.Queue`; the
controller is the only board writer, and every journalled record goes through
:class:`red_harness.kernel.writer.Writer`.

Loop state machine
------------------
``drive`` runs ``lifecycle`` then ``finish``:

* ``prepare_initial`` cleans the workspace, replays the resume normalization,
  and moves ``queued -> provisioning -> running`` (fresh) or re-attaches the
  target for a resumed phase.
* ``start_sessions`` creates one planner and ``max_concurrent_attempts``
  Executor sessions.
* ``loop`` then repeats:

  1. if nothing is in flight and a goal candidate is pending, ask the
     objective verifier (``check_objective``): done ends the loop, partial
     clears the candidate and asks the planner for the rest;
  2. if nothing is in flight and the Run is stopped or the objective is
     complete, end the loop;
  3. if a goal was proven (or the Run stopped), stop dispatching and give
     in-flight attempts ``settle_grace`` before cancelling them;
  4. otherwise ingest the hint file, fill every free Executor slot from the
     open-intent frontier, and wake the planner when the situation signature
     changed (or the heartbeat fired) and no frontier is open;
  5. block on the result queue with the engine poll interval.

* ``finish`` drains/cancels in-flight work, closes sessions and the target,
  harvests an unarchived objective artefact, decides the outcome/verdict, and
  finalizes the journal atomically.

Trust invariants preserved from the Go kernel
---------------------------------------------
Model output is a proposal only. Success comes from exactly one of two
authorities: the exploration graph (every goal ``met`` with a ``proves`` edge
to confirmed, evidence-backed fact/finding) or a verifier verdict. A configured
verifier is a required negative check: rejection, error, panic or timeout fails
the Run. Stale board revisions and malformed reports fail closed. The scope
gate runs before an Intent receives an identity, so a denied proposal never
consumes an Executor slot or an intent id. A failed attempt reopens the Intent
only while ``max_attempts_per_intent`` allows another try; it is not counted as
a stagnation round.

Deliberate simplifications (documented)
---------------------------------------
* Go carries a ``context.Context`` whose deadline produces ``timed_out`` and
  enables ``judgeOnTimeout``. The Python Runner has no run wall-time and only a
  cancellation event, so a cancelled Run finalizes ``cancelled``; the timeout
  judgement helper exists in :mod:`red_harness.kernel.objective` but is not on
  the live path.
* A Go ``panic`` at a goroutine root becomes a control error. Python has no
  panic/error split, so an unexpected exception is wrapped as
  :class:`PanicError`; expected turn errors (``HarnessError``,
  ``AgentUnavailable``, ``OSError``, ``MissingReport``) are ordinary attempt /
  reason failures.
* The artifact store port is ``put(ArtifactInput) -> Artifact`` (see
  :mod:`red_harness.kernel.evidence`); ``V5Store`` in this port does not yet
  implement it, so a Run without an artifact-capable store fails closed the
  first time it must archive evidence.
"""

from __future__ import annotations

import copy
import json
import os
import queue
import threading
import time
from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Optional

from ..agent import AgentEventKind, TurnLimits
from ..blackboard import AttemptBudget, ExploreRequest, ReasonRequest
from ..core import (
    MAX_FACT_VALUE_BYTES,
    SCOPE_ALLOW,
    SCOPE_REASON_OUT_OF_SCOPE,
    Claim,
    ClaimKind,
    ClaimVerdict,
    EdgeRel,
    FactProvenanceError,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentState,
    Node,
    NodeKind,
    NodeState,
    Outcome,
    Phase,
    ScopeDecision,
    TargetBinding,
    TerminalRun,
    Transition,
    TransitionKind,
    Usage,
    Verdict,
    VerdictAuthority,
    VerificationLevel,
    _utc,
    canonical_json,
    normalize_run_policy,
    sha256_hex,
    target_fingerprint,
    validate_claim,
    validate_intent,
    validate_reason_report,
    validate_success_verdict_with_policy,
    validate_target_binding,
)
from ..engine.explore import default_explore_strategy, run_explore_attempt
from ..engine.graph_render import graph_context_counts
from ..engine.ports import ProvisionRequest, RuntimeRequest, VerifyRequest
from ..engine.reason import default_reason_strategy
from ..engine.turn import MissingReport, run_agent_turn
from ..intentest.dag import FactIntentDAG
from ..intentest.retrieval import Retriever
from ..intentest.scheduler import pick_open_intent, reason_allowed
from ..journal import RecordType, dataclass_dict, node_claim_id
from ..redaction import LogRecord, _redact_evidence
from . import objective as objective_module
from . import evidence as evidence_module
from .entries import Entry, observation_entries
from .evidence import (
    ArtifactStoreError,
    EvidenceArchiveRequest,
    EvidenceArchiveSide,
    archive_evidence,
)
from .harvest import harvest_objective
from .safego import PanicError, capture_panic, is_panic
from .writer import ErrRunClosed, add_usage, usage_delta

__all__ = ["Controller", "ControllerError"]

# Native Pi events that are streaming presentation detail, not audit facts
# (Go ``eventSink`` filter).
_STREAMING_EVENTS = frozenset(
    ("message_update", "message_start", "tool_execution_update", "entry_appended")
)

_DEFAULT_POLL_INTERVAL = 0.020
_DEFAULT_SETTLE_GRACE = 20.0
_DEFAULT_DRAIN_TIMEOUT = 3.0
_DEFAULT_STAGNATION_ROUNDS = 3


class ControllerError(HarnessError):
    """Raised when the controller cannot drive a Run and must fail closed."""


@dataclass
class AttemptResult:
    """One settled attempt handed back to the loop (Go ``attemptResult``)."""

    intent: Intent
    attempt: IntentAttempt
    report: Any
    conclusion: str
    usage: Usage
    err: Optional[BaseException] = None


@dataclass
class ReasonResult:
    """One settled planner turn handed back to the loop (Go ``reasonResult``)."""

    report: Any
    board_revision: int
    free_slots: int
    usage: Usage
    err: Optional[BaseException] = None


@dataclass
class ActiveSlot:
    """One occupied Executor slot (Go ``activeSlot``)."""

    intent: Intent
    attempt: IntentAttempt
    token: Any = None
    cancel_reason: str = ""


class Controller:
    """The single controller for one Run (Go ``activeRun``)."""

    def __init__(self, context: Any) -> None:
        self.context = context
        self.runner = context.runner
        self.id = context.run_id
        self.spec = context.spec
        self.manifest = context.manifest
        self.digest = context.digest
        self.scope_digest = context.scope_digest
        self.writer = context.writer
        self.resumed = context.resumed
        self.root = context.root
        self.policy = normalize_run_policy(copy.deepcopy(self.manifest.policy))

        self.dirs: Any = None
        self.target: Optional[TargetBinding] = None
        self.target_owned = False

        self.sessions: dict[str, Any] = {}
        self.session_ids: list[str] = []
        self.planner: Any = None
        self.executors: dict[str, Any] = {}

        self.active: dict[str, ActiveSlot] = {}
        self.reason_in_flight = False
        self.stopped = False
        self.goal_candidate = False
        self.stagnated = False
        self.non_growth = 0
        self.reason_failures = 0
        self.hint_seen = ""
        self.bridge_seen: set[str] = set()
        self.intent_graph = getattr(self.spec, "intent_graph", None)
        self.retriever = Retriever(self.intent_graph) if self.intent_graph is not None else None
        self.planned_situation = ""
        self.last_planned_at: Optional[datetime] = None
        self.settling_since: Optional[datetime] = None
        self.objective = objective_module.ObjectiveState()
        self.cached_verdict: Optional[Verdict] = None
        self.recent_failures: list[str] = []
        # A Run wall-time budget is a deadline, not a control failure: when it
        # passes the Run finalizes timed_out (or succeeded if a last verifier
        # look proves the objective, mirroring Go's judgeOnTimeout).
        self.timed_out = False
        self.run_deadline = self._compute_run_deadline()

        self._results: "queue.Queue[tuple[str, Any]]" = queue.Queue(
            maxsize=max(self.slot_count() + 2, 4)
        )
        self._tokens: dict[str, Any] = {}
        self._token_lock = threading.Lock()
        self._usage_lock = threading.Lock()
        self._err_lock = threading.Lock()
        self._control_err: Optional[BaseException] = None
        self._cleanup_err: Optional[BaseException] = None
        self._budget_err: Optional[BaseException] = None

    # -- lifecycle ---------------------------------------------------------

    @property
    def stop(self) -> threading.Event:
        return self.context.cancel_event

    def drive(self) -> None:
        """Drive the Run to a finalized journal entry. Runner-owned thread."""
        try:
            self._lifecycle()
        except (KeyboardInterrupt, SystemExit):
            raise
        except BaseException as err:  # noqa: BLE001 - thread root must not leak
            self.set_control_error(err)
        try:
            self._finish()
        except BaseException as err:  # noqa: BLE001 - journal may be half-open
            self.context.drive_error = err
            raise

    def cancel(self) -> None:
        """Signal Run-scoped cancellation (the controller still writes)."""
        self.context.cancel_event.set()
        self._cancel_tokens()

    def _cancel_tokens(self) -> None:
        with self._token_lock:
            tokens = list(self._tokens.values())
        for token in tokens:
            try:
                token.cancel()
            except Exception:  # noqa: BLE001 - cancellation is best effort
                pass

    def _lifecycle(self) -> None:
        self._prepare_initial()
        state = self.writer.state_snapshot()
        if state.phase == Phase.VERIFYING:
            return
        # A Run persisted as stagnated must finalize without dispatching more
        # work.
        if self.stopped:
            return
        self._start_sessions()
        self._loop()

    def _prepare_initial(self) -> None:
        self._prepare_workspace()
        state = self.writer.state_snapshot()
        if self.resumed:
            self.writer.resume(self._now())
            state = self.writer.state_snapshot()
            self._adopt_persisted_state(state)
        if state.phase == Phase.QUEUED:
            self._start_fresh()
        elif state.phase == Phase.PROVISIONING:
            self._attach_target()
            now = self._now()
            entries = [
                Entry(
                    RecordType.TARGET_PROVISIONED,
                    {"binding": dataclass_dict(self.target)},
                )
            ]
            if not self._has_claim(self.writer.board_snapshot(), "goal"):
                entries.extend(self._goal_claim(now))
            self.writer.advance(
                Transition(kind=TransitionKind.PROVISIONED, at=now), *entries
            )
        elif state.phase == Phase.RUNNING:
            self._attach_target()
            self.writer.append(
                self._now(),
                Entry(
                    RecordType.TARGET_PROVISIONED,
                    {"binding": dataclass_dict(self.target)},
                ),
            )
        elif state.phase == Phase.VERIFYING:
            self._attach_target()
            self.writer.append(
                self._now(),
                Entry(
                    RecordType.TARGET_PROVISIONED,
                    {"binding": dataclass_dict(self.target)},
                ),
            )
        else:
            raise ControllerError(f"cannot resume from phase {state.phase!r}")

    def _adopt_persisted_state(self, state: Any) -> None:
        """Copy persisted exploration budgets into the live controller.

        Resuming a crashed Run must not refill stagnation rounds or the
        reasoner-failure allowance, and a Run persisted as stagnated must not
        resume exploration.
        """
        self.goal_candidate = state.goal_candidate
        self.non_growth = state.non_growth_rounds
        self.reason_failures = state.reason_failures
        self.stagnated = state.stagnated
        self.stopped = state.stagnated

    def _start_fresh(self) -> None:
        at = self._now()
        self.writer.advance(
            Transition(kind=TransitionKind.START, at=at), *self._origin_claim(at)
        )
        self._attach_target()
        at = self._now()
        entries = [
            Entry(
                RecordType.TARGET_PROVISIONED,
                {"binding": dataclass_dict(self.target)},
            )
        ]
        entries.extend(self._goal_claim(at))
        self.writer.advance(
            Transition(kind=TransitionKind.PROVISIONED, at=at), *entries
        )

    def _prepare_workspace(self) -> None:
        try:
            self.dirs = self.runner.workspace.prepare_run(
                self.root, self.id, self.spec.materialize_skills
            )
        except HarnessError:
            raise
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise ControllerError(f"prepare workspace: {err}") from err

    # -- origin/goal claims and the graph mirror ---------------------------

    def _origin_claim(self, at: datetime) -> list[Entry]:
        claim = Claim(
            id="origin",
            run_id=self.id,
            task_id=self.manifest.task.id,
            kind=ClaimKind.ORIGIN,
            description=self.manifest.task.objective,
            created_at=at,
        )
        return [
            Entry(RecordType.CLAIM_CREATED, {"claim": dataclass_dict(claim)})
        ] + self._graph_origin_nodes(claim, NodeKind.FACT, at)

    def _goal_claim(self, at: datetime) -> list[Entry]:
        claim = Claim(
            id="goal",
            run_id=self.id,
            task_id=self.manifest.task.id,
            kind=ClaimKind.GOAL,
            description=self.manifest.task.objective,
            created_at=at,
        )
        return [
            Entry(RecordType.CLAIM_CREATED, {"claim": dataclass_dict(claim)})
        ] + self._graph_origin_nodes(claim, NodeKind.GOAL, at)

    def _graph_origin_nodes(
        self, claim: Claim, kind: str, at: datetime
    ) -> list[Entry]:
        state = NodeState.OPEN if kind == NodeKind.GOAL else NodeState.CONFIRMED
        node = Node(
            id=claim.id,
            run_id=self.id,
            kind=kind,
            state=state,
            payload=_json_object(
                {"claim_id": claim.id, "description": claim.description}
            ),
            created_at=at,
            updated_at=at,
        )
        entries = [Entry(RecordType.NODE_CREATED, {"node": dataclass_dict(node)})]
        if kind == NodeKind.GOAL and self._has_node(self.writer.board_snapshot(), "origin"):
            entries.append(self._edge_entry("origin", EdgeRel.SPAWNS, claim.id, at))
        return entries

    def _graph_intent_node(self, intent: Intent, now: datetime) -> list[Entry]:
        node = Node(
            id=intent.id,
            run_id=self.id,
            kind=NodeKind.INTENT,
            state=NodeState.OPEN,
            payload=_json_object({"description": intent.description}),
            created_at=now,
            updated_at=now,
        )
        entries = [Entry(RecordType.NODE_CREATED, {"node": dataclass_dict(node)})]
        for claim_id in intent.from_claim_ids:
            entries.append(
                self._edge_entry(claim_id, EdgeRel.DERIVED_FROM, intent.id, now)
            )
        return entries

    def _graph_write_back(
        self, intent_id: str, claim: Claim, now: datetime
    ) -> list[Entry]:
        kind = NodeKind.FINDING if claim.kind == ClaimKind.FINDING else NodeKind.FACT
        node = Node(
            id=claim.id,
            run_id=self.id,
            kind=kind,
            state=NodeState.CONFIRMED,
            payload=_json_object(
                {"claim_id": claim.id, "description": claim.description}
            ),
            created_at=now,
            updated_at=now,
            source_intent_id=intent_id,
        )
        return [
            Entry(RecordType.NODE_CREATED, {"node": dataclass_dict(node)}),
            self._edge_entry(intent_id, EdgeRel.YIELDS, claim.id, now),
        ]

    def _edge_entry(self, source: str, rel: str, target: str, at: datetime) -> Entry:
        return Entry(
            RecordType.EDGE_CREATED,
            {
                "edge": {
                    "run_id": self.id,
                    "from": source,
                    "rel": rel,
                    "to": target,
                    "created_at": at,
                }
            },
        )

    def _intent_node_transition(
        self, board: Any, intent_id: str, to_state: str, reason: str, at: datetime
    ) -> Optional[Entry]:
        _index, node = board.find_node(intent_id)
        if node is None:
            return None  # not a graph-mirrored intent
        if node.state == to_state:
            return None
        return Entry(
            RecordType.NODE_STATE_CHANGED,
            {
                "node_id": intent_id,
                "from": node.state,
                "to": to_state,
                "reason": reason,
                "at": at,
            },
        )

    @staticmethod
    def _has_claim(board: Any, claim_id: str) -> bool:
        return board.find_claim(claim_id)[1] is not None

    @staticmethod
    def _has_node(board: Any, node_id: str) -> bool:
        return board.find_node(node_id)[1] is not None

    # -- target ------------------------------------------------------------

    def _attach_target(self) -> None:
        self.target = self._provision()
        self.target_owned = self.spec.provisioner is not None

    def _provision(self) -> TargetBinding:
        spec = self.manifest.target
        if self.spec.provisioner is None:
            return TargetBinding(
                target_id=target_fingerprint(spec),
                addresses=list(spec.addresses),
                isolation=spec.isolation,
            )
        try:
            binding = self.spec.provisioner.provision(
                ProvisionRequest(
                    run_id=self.id,
                    task=self.manifest.task,
                    target=spec,
                    policy=self.policy,
                )
            )
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise ControllerError(f"provision target: {err}") from err
        if not isinstance(binding, TargetBinding):
            raise ControllerError("provision target: provisioner returned no binding")
        if not binding.target_id:
            binding.target_id = target_fingerprint(spec)
        if not binding.addresses:
            binding.addresses = list(spec.addresses)
        if not binding.isolation:
            binding.isolation = spec.isolation
        validate_target_binding(spec, binding)
        return binding

    # -- sessions ----------------------------------------------------------

    def _slot_count(self) -> int:
        count = self.policy.exploration.max_concurrent_attempts
        return count if count > 0 else 1

    # Go spelling kept for tests that reach into the controller.
    def slot_count(self) -> int:
        return self._slot_count()

    def _start_sessions(self) -> None:
        self.planner = self._start_session(
            "planner", "reasoner", self.spec.reasoner
        )
        self.executors = {}
        for index in range(1, self._slot_count() + 1):
            session_id = f"executor-{index}"
            self.executors[session_id] = self._start_session(
                session_id, "executor", self.spec.executor
            )

    def _start_session(self, session_id: str, role: str, agent: Any) -> Any:
        if agent.runtime is None:
            raise ControllerError(f"{role} runtime is required")
        if self.dirs is None:
            raise ControllerError("run workspace is not prepared")
        try:
            workspace_dir = self.dirs.prepare_session(session_id)
        except HarnessError:
            raise
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise ControllerError(f"prepare session {session_id}: {err}") from err
        env = self._build_environment(session_id, agent, workspace_dir)
        try:
            session = agent.runtime.new_session(
                RuntimeRequest(
                    run_id=self.id,
                    session_id=session_id,
                    role=role,
                    agent=agent,
                    task=self.manifest.task,
                    target=self.target,
                    workspace_dir=workspace_dir,
                    task_dir=self.dirs.task_dir(),
                    skills_dir=self.dirs.skills_dir(),
                    env=env,
                    redactor=self.writer.redactor,
                )
            )
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise ControllerError(f"start {role} session: {err}") from err
        if session is None:
            raise ControllerError(f"start {role} session: runtime returned no session")
        self.sessions[session_id] = session
        self.session_ids.append(session_id)
        logs = _call_or_none(session, "logs")
        if logs is not None:
            threading.Thread(
                target=self._pump_logs,
                args=(session_id, logs),
                name=f"harness-logs-{self.id}-{session_id}",
                daemon=True,
            ).start()
        return session

    def _build_environment(
        self, session_id: str, agent: Any, workspace_dir: str
    ) -> dict[str, str]:
        env = {
            "HARNESS_RUN_ID": self.id,
            "HARNESS_SESSION_ID": session_id,
            "HARNESS_TARGET_ID": self.target.target_id if self.target else "",
            "HARNESS_WORKSPACE": workspace_dir,
            "HARNESS_TASK_DIR": self.dirs.task_dir(),
            "HARNESS_SKILLS_DIR": self.dirs.skills_dir(),
            "HOME": "/workspace",
        }
        for key, value in (agent.env or {}).items():
            env[key] = value
        lookup = getattr(self.runner.secrets, "lookup_env", None)
        if not callable(lookup):

            def lookup(_name: str) -> tuple[str, bool]:
                return "", False

        for key in agent.env_from:
            value, ok = lookup(key)
            if ok:
                env[key] = value
        for key in self.spec.secret_env:
            value, ok = lookup(key)
            if ok:
                env[key] = value
        return env

    def _pump_logs(self, session_id: str, logs: Any) -> None:
        while True:
            if self.stop.is_set():
                return
            try:
                log = logs.get(timeout=0.1)
            except queue.Empty:
                continue
            except Exception:  # noqa: BLE001 - stream closed
                return
            if log is None:
                return
            try:
                self.writer.append_log(
                    LogRecord(
                        run_id=self.id,
                        session_id=session_id,
                        stream=str(getattr(log, "stream", "") or ""),
                        time=self._now(),
                        text=str(getattr(log, "text", "") or ""),
                    )
                )
            except (ErrRunClosed, TerminalRun):
                return
            except BaseException as err:  # noqa: BLE001 - best effort
                if not self.stop.is_set():
                    self.set_control_error(err)
                return

    # -- the loop ----------------------------------------------------------

    def _loop(self) -> None:
        interval = self.policy.exploration.engine_poll_interval
        if interval <= 0:
            interval = _DEFAULT_POLL_INTERVAL
        while True:
            if self.stop.is_set():
                return
            if self._run_deadline_passed():
                self.timed_out = True
                return
            if (
                not self.active
                and not self.reason_in_flight
                and self.goal_candidate
            ):
                done = objective_module.check_objective(self)
                if done:
                    return
                # Partial: the candidate was cleared inside the check, so the
                # loop continues and the planner is asked for the rest.
            if not self.active and not self.reason_in_flight and (
                self.stopped
                or (self.objective.checked and self.objective.complete)
            ):
                return
            # A proven goal closes the Run: stop dispatching immediately, but
            # let an in-flight attempt settle for a short grace period so the
            # evidence it already holds is archived. Past the grace period it
            # is cancelled, which bounds the verdict against a turn that never
            # settles.
            if self.goal_candidate or self.stopped:
                if self.active and self._reached_settle_grace():
                    self._cancel_active("run reached its goal")
                item = self._take(interval)
                if item is None:
                    continue
                self._handle_result(item)
                continue
            if not self.stopped and not self.goal_candidate:
                # Operator guidance is ingested before dispatch so the round
                # that starts because of it already sees the hint in its graph.
                self._ingest_hint()
                # Fill every idle Executor slot from the open-intent frontier.
                # Stop when a slot is full: an open Intent that cannot be
                # claimed must not be retried in this same turn, or the loop
                # never reaches the result queue.
                while self._free_slots() > 0:
                    intent = self._open_intent()
                    if intent is None:
                        break
                    before = len(self.active)
                    self._start_attempt(intent)
                    if len(self.active) == before:
                        following = self._open_intent()
                        if following is not None and following.id == intent.id:
                            break
                # Planning only runs when the situation changed or the
                # heartbeat fired. Frontier mode adds one more gate: an open
                # Intent is already the next unit of work, so Reason waits
                # until that frontier drains.
                if (
                    reason_allowed(
                        frontier_open=self._frontier_open(),
                        in_flight=self.reason_in_flight,
                        new_input=self._planner_has_new_input(),
                    )
                ):
                    self._start_reason()
            item = self._take(interval)
            if item is None:
                continue
            self._handle_result(item)

    def _take(self, timeout: float) -> Optional[tuple[str, Any]]:
        if self.stop.is_set():
            return None
        if self.run_deadline is not None:
            remaining = self.run_deadline - self._now().timestamp()
            if remaining <= 0:
                return None
            timeout = min(timeout, remaining)
        try:
            return self._results.get(timeout=timeout)
        except queue.Empty:
            return None

    def _handle_result(self, item: tuple[str, Any]) -> None:
        kind, result = item
        if kind == "attempt":
            self._handle_attempt(result)
        else:
            self._handle_reason(result)

    def _open_intent(self) -> Optional[Intent]:
        # Intentest scheduler: Explore is the regular priority and the oldest
        # open Intent is claimed first, with a deterministic tie-break.
        return pick_open_intent(self.writer.board_snapshot().intents)

    def _free_slots(self) -> int:
        return max(0, self._slot_count() - len(self.active))

    def _frontier_open(self) -> bool:
        if self.policy.exploration.max_proposals <= 0:
            return False
        return any(
            intent.state == IntentState.OPEN
            for intent in self.writer.board_snapshot().intents
        )

    def _idle_executor(self) -> Optional[tuple[str, Any]]:
        busy = {slot.attempt.session_id for slot in self.active.values()}
        for index in range(1, self._slot_count() + 1):
            session_id = f"executor-{index}"
            if session_id in busy:
                continue
            session = self.executors.get(session_id)
            if session is None:
                continue
            return session_id, session
        return None

    # -- scope gate --------------------------------------------------------

    def _scope_decision(self, intent: Intent) -> ScopeDecision:
        scope = self.manifest.scope
        if scope is None:
            return SCOPE_ALLOW
        now = self._now()
        target = str(intent.target or "").strip()
        if target:
            return scope.check(target, intent.class_, now)
        addresses = list(self.target.addresses) if self.target else []
        if not addresses:
            return ScopeDecision(False, SCOPE_REASON_OUT_OF_SCOPE)
        for address in addresses:
            decision = scope.check(address, intent.class_, now)
            if not decision.allow:
                return decision
        return SCOPE_ALLOW

    def _admit_intent(self, intent: Intent) -> tuple[str, bool]:
        decision = self._scope_decision(intent)
        if decision.allow:
            return "", True
        return decision.reason, False

    def _record_denial(self, intent: Intent, reason: str, at: datetime) -> Entry:
        return Entry(
            RecordType.INTENT_DENIED,
            {
                "intent_id": intent.id,
                "description": intent.description,
                "class": intent.class_,
                "target": intent.target,
                "reason": reason,
                "scope_digest": self.scope_digest,
                "at": at,
            },
        )

    # -- attempts ----------------------------------------------------------

    def _start_attempt(self, intent: Intent) -> None:
        # Defence in depth: the proposal gate already refused what the scope
        # does not allow, but a resumed journal can carry open Intents created
        # before the envelope existed, and a window can close mid-Run.
        reason, admitted = self._admit_intent(intent)
        if not admitted:
            now = self._now()
            board = self.writer.board_snapshot()
            entries = [
                self._record_denial(intent, reason, now),
                Entry(
                    RecordType.INTENT_ABANDONED,
                    {"intent_id": intent.id, "reason": reason, "at": now},
                ),
            ]
            transition = self._intent_node_transition(
                board, intent.id, NodeState.ABANDONED, reason, now
            )
            if transition is not None:
                entries.append(transition)
            self.writer.append(now, *entries)
            return

        idle = self._idle_executor()
        if idle is None:
            return
        session_id, session = idle

        now = self._now()
        claimed = copy.deepcopy(intent)
        claimed.state = IntentState.CLAIMED
        claimed.executor_id = session_id
        claimed.claimed_at = now
        attempt_id = self.writer.entity("attempt")
        attempt = IntentAttempt(
            id=attempt_id,
            run_id=self.id,
            intent_id=intent.id,
            session_id=session_id,
            phase=IntentAttemptPhase.RUNNING,
            started_at=now,
        )
        board = self.writer.board_snapshot()
        entries = [
            Entry(
                RecordType.INTENT_CLAIMED,
                {"intent_id": intent.id, "executor_id": session_id, "at": now},
            ),
            Entry(
                RecordType.ATTEMPT_STARTED,
                {"attempt": dataclass_dict(attempt)},
            ),
        ]
        transition = self._intent_node_transition(
            board, intent.id, NodeState.RUNNING, "", now
        )
        if transition is not None:
            entries.append(transition)
        self.writer.append(now, *entries)

        from ..engine.turn import CancelToken

        token = CancelToken()
        wall = self.policy.exploration.max_wall_time_per_attempt
        if wall > 0:
            token.set_deadline(wall)
        slot = ActiveSlot(intent=claimed, attempt=attempt, token=token)
        self.active[attempt_id] = slot
        with self._token_lock:
            self._tokens[attempt_id] = token
        threading.Thread(
            target=self._run_attempt,
            args=(claimed, attempt, session_id, session, token),
            name=f"harness-attempt-{attempt_id}",
            daemon=True,
        ).start()

    def _run_attempt(
        self,
        intent: Intent,
        attempt: IntentAttempt,
        session_id: str,
        session: Any,
        token: Any,
    ) -> None:
        report: Any = None
        conclusion = ""
        run_err: Optional[BaseException] = None
        usage = Usage()
        try:
            usage_before = session.usage()
            try:
                session.reset()
                report, conclusion = run_explore_attempt(
                    session,
                    self._explore_request(intent, session_id),
                    TurnLimits(
                        max_tool_calls=self.policy.exploration.max_tool_calls_per_attempt,
                        max_assistant_bytes=self.policy.context.max_assistant_bytes,
                        stop_when=self._stop_probe(session_id),
                    ),
                    self.policy.exploration.conclude_timeout,
                    self._event_sink(),
                    self._explore_strategy(),
                    self.runner.clock,
                    self.runner.workspace,
                    cancel=token,
                )
            except BaseException as err:  # noqa: BLE001 - protocol boundary
                run_err = self._worker_error(err)
            try:
                usage = usage_delta(usage_before, session.usage())
            except BaseException as err:  # noqa: BLE001 - adapter boundary
                if run_err is None:
                    run_err = self._worker_error(err)
        except BaseException as err:  # noqa: BLE001 - never leak a slot
            run_err = self._worker_error(err)
        self._deliver(
            ("attempt", AttemptResult(intent, attempt, report, conclusion, usage, run_err))
        )

    def _handle_attempt(self, result: AttemptResult) -> None:
        slot = self.active.pop(result.attempt.id, None)
        if slot is not None and slot.token is not None:
            slot.token.cancel()
        with self._token_lock:
            self._tokens.pop(result.attempt.id, None)
        self._add_usage(result.usage)
        result.attempt.finished_at = self._now()
        result.attempt.conclusion = result.conclusion

        if result.err is not None:
            if is_panic(result.err):
                self.set_control_error(result.err)
                raise result.err
            return self._fail_attempt(
                result, self.writer.redactor.redact(str(result.err)), False
            )
        if result.report is None or result.report.claim is None:
            return self._fail_attempt(result, "attempt produced no claim", False)
        now = self._now()
        proposal = result.report.claim
        if not ClaimKind.requires_evidence(proposal.kind):
            return self._fail_attempt(
                result, "attempt produced an unsupported claim kind", False
            )
        selected = _referenced_observations(result.report)
        side = EvidenceArchiveSide()
        try:
            observations = archive_evidence(
                self.runner.store,
                self.writer.redactor,
                self.runner.workspace,
                EvidenceArchiveRequest(
                    now=now,
                    run_id=self.id,
                    intent_id=result.intent.id,
                    attempt_id=result.attempt.id,
                    session_id=result.attempt.session_id,
                    workspace_dir=self.dirs.session_dir(result.attempt.session_id),
                    target=self.target,
                    observations=selected,
                    max_files=self.policy.evidence.max_evidence_files_per_attempt,
                    max_file_bytes=self.policy.evidence.max_artifact_bytes,
                    max_total_bytes=self.policy.evidence.max_attempt_artifact_bytes,
                ),
                side,
            )
        except ArtifactStoreError as err:
            self.set_control_error(err)
            raise
        except FactProvenanceError as err:
            # Keep the detail: "fact 2 cites X" tells the planner what to fix,
            # the constant only tells it that something went wrong.
            return self._fail_attempt(
                result,
                self.writer.redactor.redact("fact_provenance_missing: " + str(err)),
                False,
            )
        except BaseException as err:  # noqa: BLE001 - report boundary
            return self._fail_attempt(
                result, self.writer.redactor.redact(str(err)), False
            )

        claim_id = self.writer.entity("claim")
        entries: list[Entry] = []
        for rejection in side.rejections:
            entries.append(
                Entry(
                    RecordType.FACT_REJECTED,
                    {
                        "attempt_id": result.attempt.id,
                        "observation": rejection.observation,
                        "index": rejection.index,
                        "reason": self.writer.redactor.redact(rejection.reason),
                        "at": now,
                    },
                )
            )
        observation_records, observation_ids, artifact_ids = observation_entries(
            observations
        )
        entries.extend(observation_records)
        claim = Claim(
            id=claim_id,
            run_id=self.id,
            task_id=self.manifest.task.id,
            kind=proposal.kind,
            description=proposal.description,
            source_intent_id=result.intent.id,
            observation_ids=observation_ids,
            artifact_ids=artifact_ids,
            created_at=now,
        )
        try:
            validate_claim(claim)
        except HarnessError as err:
            return self._fail_attempt(
                result, self.writer.redactor.redact(str(err)), False
            )
        result.attempt.phase = IntentAttemptPhase.CONCLUDED
        entries.extend(
            [
                Entry(RecordType.CLAIM_CREATED, {"claim": dataclass_dict(claim)}),
                Entry(
                    RecordType.ATTEMPT_CONCLUDED,
                    {
                        "attempt_id": result.attempt.id,
                        "conclusion": result.conclusion,
                        "at": now,
                    },
                ),
                Entry(
                    RecordType.INTENT_CONCLUDED,
                    {
                        "intent_id": result.intent.id,
                        "result_claim_id": claim.id,
                        "at": now,
                    },
                ),
            ]
        )
        entries.extend(self._graph_write_back(result.intent.id, claim, now))
        transition = self._intent_node_transition(
            self.writer.board_snapshot(), result.intent.id, NodeState.DONE, "", now
        )
        if transition is not None:
            entries.append(transition)
        self.writer.append(now, *entries)
        self.non_growth = 0
        self._emit_intent_bridge(observations, now)

    def _emit_intent_bridge(self, observations: list[Any], now: datetime) -> None:
        """Inject the Intentest asynchronous prior after new facts land.

        The bridge is advisory and never creates an Intent. It is written as a
        hint node (the paper's ``prompt`` channel), stripped of scores, pattern
        ids and matching-method metadata, so the next planner turn sees a
        suggestion without mistaking it for evidence.
        """
        if self.retriever is None:
            return
        if self.goal_candidate or self.stopped:
            return
        new_facts = [fact for observation in observations for fact in observation.facts]
        if not new_facts:
            return
        board = self.writer.board_snapshot()
        facts = _bounded_facts(board.observations)
        try:
            predictions = self.retriever.retrieve(
                objective=self.manifest.task.objective, facts=facts, limit=1
            )
            if not predictions:
                return
            pending = [
                intent.description
                for intent in board.intents
                if intent.state in (IntentState.OPEN, IntentState.CLAIMED)
            ]
            prompt = self.retriever.bridge(
                predictions[0],
                objective=self.manifest.task.objective,
                facts=new_facts,
                pending=pending,
            )
        except BaseException:  # noqa: BLE001 - the prior is advisory, never fatal
            return
        if prompt is None:
            return
        text = _truncate(prompt.render(), 4 << 10)
        if not text or text in self.bridge_seen or text == self.hint_seen:
            return
        node_id = self.writer.entity("hint")
        node = Node(
            id=node_id,
            run_id=self.id,
            kind=NodeKind.HINT,
            state=NodeState.ACTIVE,
            payload=_json_object({"description": text, "source": "intentest.bridge"}),
            created_at=now,
            updated_at=now,
        )
        self.writer.append(now, Entry(RecordType.NODE_CREATED, {"node": dataclass_dict(node)}))
        self.bridge_seen.add(text)

    def _fail_attempt(
        self, result: AttemptResult, error_text: str, control: bool
    ) -> None:
        now = self._now()
        text = str(error_text or "").strip()
        if text:
            self.recent_failures.append(_truncate(text, 240))
            if len(self.recent_failures) > 3:
                self.recent_failures = self.recent_failures[-3:]
        result.attempt.phase = IntentAttemptPhase.FAILED
        result.attempt.error = error_text
        result.attempt.finished_at = now
        # A late failure on a Run whose goal is already proven must not reopen
        # the Intent: the verdict is being finalized from the graph. The attempt
        # is still recorded as cancelled so post-mortems do not report work
        # that was still in flight after the Run finalized.
        if (
            self.goal_candidate
            and not self.reason_in_flight
            and self.settling_since is not None
        ):
            result.attempt.phase = IntentAttemptPhase.CANCELLED
            board = self.writer.board_snapshot()
            entries = self._canceled_attempt_entries(
                board,
                result.attempt.id,
                result.intent.id,
                "goal proven before attempt settled",
                now,
            )
            self.writer.append(now, *entries)
            return
        board = self.writer.board_snapshot()
        entries = [
            Entry(
                RecordType.ATTEMPT_FAILED,
                {
                    "attempt_id": result.attempt.id,
                    "error": error_text,
                    "at": now,
                },
            )
        ]
        attempts = len(self._attempts_for(result.intent.id))
        reopened = attempts < self.policy.exploration.max_attempts_per_intent
        node_state = NodeState.OPEN
        if reopened:
            entries.append(
                Entry(RecordType.INTENT_REOPENED, {"intent_id": result.intent.id, "at": now})
            )
        else:
            node_state = NodeState.ABANDONED
            entries.append(
                Entry(
                    RecordType.INTENT_ABANDONED,
                    {
                        "intent_id": result.intent.id,
                        "reason": error_text,
                        "at": now,
                    },
                )
            )
        transition = self._intent_node_transition(
            board, result.intent.id, node_state, error_text, now
        )
        if transition is not None:
            entries.append(transition)
        self.writer.append(now, *entries)
        if control:
            raise ControllerError(f"attempt failed: {error_text}")

    def _canceled_attempt_entries(
        self,
        board: Any,
        attempt_id: str,
        intent_id: str,
        reason: str,
        at: datetime,
    ) -> list[Entry]:
        entries = [
            Entry(RecordType.ATTEMPT_CANCELLED, {"attempt_id": attempt_id, "at": at})
        ]
        abandoned = False
        _index, intent = board.find_intent(intent_id)
        if intent is not None and intent.state == IntentState.CLAIMED:
            entries.append(
                Entry(
                    RecordType.INTENT_ABANDONED,
                    {"intent_id": intent_id, "reason": reason, "at": at},
                )
            )
            abandoned = True
        if abandoned:
            transition = self._intent_node_transition(
                board, intent_id, NodeState.ABANDONED, reason, at
            )
            if transition is not None:
                entries.append(transition)
        return entries

    def _attempts_for(self, intent_id: str) -> list[IntentAttempt]:
        return [
            attempt
            for attempt in self.writer.board_snapshot().attempts
            if attempt.intent_id == intent_id
        ]

    # -- reason ------------------------------------------------------------

    def _start_reason(self) -> None:
        if self.reason_in_flight:
            return
        board = self.writer.board_snapshot()
        free_slots = self._free_slots()
        self.reason_in_flight = True
        # Mark this situation as planned so the loop does not immediately
        # re-plan the same board while this turn is in flight.
        self.planned_situation = _situation_signature(board)
        self.last_planned_at = self._now()
        revision = board.revision
        try:
            request = self._reason_request(board, free_slots)
            self.writer.append(
                self._now(),
                Entry(
                    RecordType.REASON_STARTED,
                    {
                        "board_revision": revision,
                        "can_create_intent": request.can_create_intent,
                    },
                ),
            )
        except BaseException:
            self.reason_in_flight = False
            raise

        from ..engine.turn import CancelToken

        token = CancelToken()
        wall = self.policy.exploration.max_reasoner_wall_time
        if wall > 0:
            token.set_deadline(wall)
        with self._token_lock:
            self._tokens["reason"] = token
        threading.Thread(
            target=self._run_reason,
            args=(request, revision, free_slots, token),
            name=f"harness-reason-{self.id}",
            daemon=True,
        ).start()

    def _run_reason(
        self, request: ReasonRequest, revision: int, free_slots: int, token: Any
    ) -> None:
        report: Any = None
        run_err: Optional[BaseException] = None
        usage = Usage()
        try:
            usage_before = self.planner.usage()
            try:
                self.planner.reset()
                prompt = self._reason_strategy().prompt(request)
                self.runner.workspace.clear_report(
                    self.dirs.session_dir("planner")
                )
                turn = run_agent_turn(
                    self.planner,
                    prompt,
                    TurnLimits(
                        max_tool_calls=self.policy.exploration.max_reasoner_tool_calls,
                        max_assistant_bytes=self.policy.context.max_assistant_bytes,
                    ),
                    self._event_sink(),
                    self.runner.clock,
                    cancel=token,
                    abort_on_failure=True,
                )
                try:
                    turn.report = self.runner.workspace.read_report(
                        self.dirs.session_dir("planner"),
                        self.policy.evidence.max_report_bytes,
                    )
                except FileNotFoundError:
                    # The planner may answer inline instead of writing
                    # report.json. Its strategy still validates the payload
                    # strictly, so fall back to the assistant text rather than
                    # burning a reasoner failure.
                    turn.report = turn.assistant_text.strip().encode("utf-8")
                report = self._reason_strategy().parse(request, turn)
            except BaseException as err:  # noqa: BLE001 - protocol boundary
                run_err = self._worker_error(err)
            try:
                usage = usage_delta(usage_before, self.planner.usage())
            except BaseException as err:  # noqa: BLE001 - adapter boundary
                if run_err is None:
                    run_err = self._worker_error(err)
        except BaseException as err:  # noqa: BLE001 - never leak reasonInFlight
            run_err = self._worker_error(err)
        self._deliver(
            ("reason", ReasonResult(report, revision, free_slots, usage, run_err))
        )

    def _handle_reason(self, result: ReasonResult) -> None:
        self.reason_in_flight = False
        with self._token_lock:
            self._tokens.pop("reason", None)
        self._add_usage(result.usage)
        if result.err is not None:
            if is_panic(result.err):
                self.set_control_error(result.err)
                raise result.err
            return self._reject_reason(result, result.err)
        board = self.writer.board_snapshot()
        report = result.report
        if report is None:
            return self._reject_reason(
                result, ControllerError("reason turn produced no report")
            )
        # Concurrent attempts advance the board while the planner thinks, so the
        # report stays valid as long as it read a revision at or after the one
        # captured at turn start.
        if (
            report.board_revision != 0
            and report.board_revision < result.board_revision
        ):
            return self._reject_reason(
                result,
                HarnessError(
                    f"stale reason board revision {report.board_revision}, "
                    f"want at least {result.board_revision}"
                ),
            )
        if report.goal_candidate is not None:
            try:
                self._validate_goal_candidate(board, report.goal_candidate)
            except HarnessError as err:
                # An early judgement, not a protocol violation: a planner that
                # says "this is done" while evidence is still landing is told
                # "not yet" without burning its failure budget.
                self.planned_situation = ""
                self.writer.append(
                    self._now(), Entry(RecordType.REASON_COMPLETED, {})
                )
                if result.free_slots <= 0:
                    return
                return self._no_progress(str(err))
            self.reason_failures = 0
            self.goal_candidate = True
            self.writer.append(
                self._now(),
                Entry(RecordType.REASON_COMPLETED, {"goal_candidate": True}),
            )
            return
        # prove_goal is the in-graph success authority: mark goals met, then
        # let the normal goal-candidate transition carry the Run into
        # verification.
        if report.proofs:
            try:
                self._apply_proofs(report.proofs)
            except HarnessError as err:
                self.planned_situation = ""
                self.writer.append(
                    self._now(), Entry(RecordType.REASON_COMPLETED, {})
                )
                return self._no_progress(str(err))
            self.reason_failures = 0
            if self.writer.board_snapshot().goals_met():
                self.goal_candidate = True
            self.writer.append(
                self._now(),
                Entry(
                    RecordType.REASON_COMPLETED,
                    {"goal_candidate": self.goal_candidate},
                ),
            )
            return
        # The planner may be woken while every slot is busy. Judge its
        # proposals against the ceiling it was shown: the free-slot count,
        # unless frontier mode (max_proposals) raised it.
        shown_slots = max(result.free_slots, 0)
        ceiling = shown_slots
        limit = self.policy.exploration.max_proposals
        if limit > 0:
            ceiling = limit
        if ceiling <= 0 and report.intents:
            self._record_truncation(
                "reason:intents-full", len(report.intents), 0, len(report.intents)
            )
            report.intents = []
        if not report.intents:
            self.writer.append(
                self._now(), Entry(RecordType.REASON_COMPLETED, {})
            )
            if result.free_slots <= 0:
                # The planner was told not to propose and complied. That is
                # neither progress nor a stall: attempts are still running.
                return
            # Clear the planned marker so the loop actually wakes it again:
            # the situation signature is unchanged, so nothing else would.
            self.planned_situation = ""
            return self._no_progress(
                "reason produced no intents while executor slots were free"
            )
        try:
            validate_reason_report(report, ceiling > 0, ceiling)
        except HarnessError as err:
            return self._reject_reason(result, err)
        # Hitting the Intent ceiling is a resource limit, not a control
        # failure: hand the decision to the graph authority.
        max_total = self.policy.exploration.max_total_intents
        if max_total > 0 and len(board.intents) + len(report.intents) > max_total:
            self.reason_failures = 0
            self.goal_candidate = True
            self.writer.append(
                self._now(),
                Entry(RecordType.REASON_COMPLETED, {"goal_candidate": True}),
            )
            return

        now = self._now()
        entries: list[Entry] = []
        intent_ids: list[str] = []
        denied = 0
        # The fact-intent DAG gate: an Intent may only be triggered by a
        # confirmed fact/finding. Without this, target text that reached the
        # planner could authorise its own follow-up action.
        dag = FactIntentDAG(board.nodes, board.edges)
        for proposal in report.intents:
            candidate = Intent(
                id="",
                run_id=self.id,
                from_claim_ids=list(proposal.from_ids),
                description=proposal.description,
                state="",
                class_=proposal.class_,
                target=proposal.target,
            )
            # The gate runs before an identity is allocated: a refused proposal
            # has no board identity, so it must not consume an Intent id.
            reason, admitted = self._admit_intent(candidate)
            if not admitted:
                entries.append(self._record_denial(candidate, reason, now))
                denied += 1
                continue
            intent_id = self.writer.entity("intent")
            intent = Intent(
                id=intent_id,
                run_id=self.id,
                from_claim_ids=list(proposal.from_ids),
                description=proposal.description,
                state=IntentState.OPEN,
                class_=proposal.class_,
                target=proposal.target,
                created_at=now,
            )
            try:
                validate_intent(intent)
            except HarnessError as err:
                return self._reject_reason(result, err)
            for claim_id in intent.from_claim_ids:
                if not self._has_claim(board, claim_id):
                    return self._reject_reason(
                        result,
                        HarnessError(
                            f"intent source claim {claim_id!r} does not exist"
                        ),
                    )
            trigger_error = dag.trigger_error(intent.from_claim_ids)
            if trigger_error:
                return self._reject_reason(result, HarnessError(trigger_error))
            entries.append(
                Entry(
                    RecordType.INTENT_PROPOSED,
                    {"intent": dataclass_dict(intent)},
                )
            )
            entries.extend(self._graph_intent_node(intent, now))
            intent_ids.append(intent.id)
        self.reason_failures = 0
        # A round whose every proposal was refused is not a protocol failure,
        # but it is still no progress.
        if not intent_ids and denied > 0:
            entries.append(Entry(RecordType.REASON_COMPLETED, {}))
            self.writer.append(now, *entries)
            self.planned_situation = ""
            return self._no_progress("every proposed intent was denied by scope")
        entries.append(
            Entry(RecordType.REASON_COMPLETED, {"intent_ids": intent_ids})
        )
        self.writer.append(now, *entries)

    def _reject_reason(self, result: ReasonResult, error: BaseException) -> None:
        self.reason_failures += 1
        # A rejected report must not count as "this situation was considered":
        # clear the marker so the loop retries the same board.
        self.planned_situation = ""
        redacted = self.writer.redactor.redact(str(error))
        now = self._now()
        try:
            self.writer.append(
                now,
                Entry(
                    RecordType.REASON_REJECTED,
                    {"error": redacted, "at": now},
                ),
            )
        except (ErrRunClosed, TerminalRun):
            raise
        max_failures = self.policy.exploration.max_reasoner_failures
        if max_failures > 0 and self.reason_failures >= max_failures:
            self._stagnate("reasoner failures reached the configured maximum")

    def _apply_proofs(self, proofs: list[Any]) -> None:
        board = self.writer.board_snapshot()
        entries: list[Entry] = []
        now = self._now()
        for proof in proofs:
            _index, goal = board.find_node(proof.goal_id)
            if goal is None:
                raise HarnessError(f"proof goal {proof.goal_id!r} does not exist")
            if goal.kind != NodeKind.GOAL:
                raise HarnessError(
                    f"proof target {proof.goal_id!r} is a {goal.kind} node, not a goal"
                )
            _index, evidence = board.find_node(proof.evidence_id)
            if evidence is None:
                raise HarnessError(
                    f"proof evidence {proof.evidence_id!r} does not exist"
                )
            if evidence.kind not in (NodeKind.FINDING, NodeKind.FACT):
                raise HarnessError(
                    f"proof evidence {proof.evidence_id!r} is a {evidence.kind} node; "
                    "cite a finding or fact that records what was observed"
                )
            if evidence.state != NodeState.CONFIRMED:
                raise HarnessError(
                    f"proof evidence {proof.evidence_id!r} is {evidence.state}, not confirmed"
                )
            if not _node_has_provenance(board, evidence):
                raise HarnessError(
                    f"proof evidence {proof.evidence_id!r} records no observation or "
                    "artifact; prove the goal from evidence an attempt actually archived"
                )
            entries.append(
                Entry(
                    RecordType.GOAL_MET,
                    {
                        "goal_id": proof.goal_id,
                        "evidence_id": proof.evidence_id,
                        "reason": proof.reason,
                        "at": now,
                    },
                )
            )
        self.writer.append(now, *entries)
        self._complete_open_intents(now)

    def _complete_open_intents(self, now: datetime) -> None:
        """Intentest goal migration: unfinished, unclaimed Intents are COMPLETED.

        A proven goal closes scheduling. Open Intents can no longer run, so they
        move to the terminal ``completed`` state instead of staying ``open``
        forever in reports. Claimed Intents are left alone: an attempt is still
        in its settle-grace window and must conclude or abandon on its own.
        """
        board = self.writer.board_snapshot()
        if not board.goals_met():
            return
        entries: list[Entry] = []
        for intent in board.intents:
            if intent.state != IntentState.OPEN:
                continue
            entries.append(
                Entry(
                    RecordType.INTENT_COMPLETED,
                    {
                        "intent_id": intent.id,
                        "reason": "goal proven",
                        "at": now,
                    },
                )
            )
            transition = self._intent_node_transition(
                board, intent.id, NodeState.DONE, "goal proven", now
            )
            if transition is not None:
                entries.append(transition)
        if entries:
            self.writer.append(now, *entries)

    def _validate_goal_candidate(self, board: Any, candidate: Any) -> None:
        """Reject a goal candidate while nothing an attempt observed exists."""
        cited = False
        for claim_id in candidate.from_ids:
            _index, claim = board.find_claim(claim_id)
            if claim is None:
                raise HarnessError(
                    f"goal candidate cites claim {claim_id!r}, which does not exist"
                )
            if (
                ClaimKind.requires_evidence(claim.kind)
                and (claim.observation_ids or claim.artifact_ids)
                and _claim_has_confirmed_evidence_node(board, claim.id)
            ):
                cited = True
        if cited:
            return
        if self.active:
            raise HarnessError(
                f"{len(self.active)} attempt(s) are still running and no cited "
                "evidence has landed yet; the goal cannot be judged before it reports"
            )
        raise HarnessError(
            "goal candidate cited no claim with observations or artifacts; "
            "nothing has been observed yet"
        )

    # -- stagnation / progress --------------------------------------------

    def _no_progress(self, reason: str) -> None:
        self.non_growth += 1
        limit = self.policy.exploration.stagnation_rounds
        if limit <= 0:
            limit = _DEFAULT_STAGNATION_ROUNDS
        state = self.writer.state_snapshot()
        self.writer.round(
            self._now(), state.usage, self.non_growth, self.reason_failures, False
        )
        if self.non_growth < limit:
            return
        self._stagnate(reason)

    def _stagnate(self, reason: str) -> None:
        if self.stopped:
            return
        self.stopped = True
        self.stagnated = True
        state = self.writer.state_snapshot()
        self.writer.round(
            self._now(), state.usage, self.non_growth, self.reason_failures, True
        )

    def _add_usage(self, delta: Usage) -> None:
        if delta is None or delta.empty():
            return
        with self._usage_lock:
            state = self.writer.state_snapshot()
            next_usage = add_usage(state.usage, delta)
            try:
                self.writer.round(
                    self._now(),
                    next_usage,
                    self.non_growth,
                    self.reason_failures,
                    self.stagnated,
                )
            except BaseException as err:  # noqa: BLE001 - persistence boundary
                self.set_control_error(err)
                raise
            breach = budget_breach(self.policy.budget, next_usage)
            if breach is not None:
                self._set_budget_error(breach)
                self.cancel()

    # -- settle / drain ----------------------------------------------------

    def _reached_settle_grace(self) -> bool:
        grace = self.policy.exploration.settle_grace
        if grace <= 0:
            grace = _DEFAULT_SETTLE_GRACE
        now = self._now()
        if self.settling_since is None:
            self.settling_since = now
            return False
        return (now - self.settling_since).total_seconds() >= grace

    def _cancel_active(self, reason: str) -> None:
        for slot in self.active.values():
            if slot.token is not None:
                slot.token.cancel()
            slot.cancel_reason = reason

    def _stop_work(self) -> None:
        drain = self.policy.exploration.drain_timeout
        if drain <= 0:
            drain = _DEFAULT_DRAIN_TIMEOUT
        pending = dict(self.active)
        for slot in pending.values():
            if slot.token is not None:
                slot.token.cancel()
        deadline = time.monotonic() + drain
        while pending:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                for attempt_id, slot in pending.items():
                    self.active.pop(attempt_id, None)
                    self._record_canceled_slot(slot)
                pending = {}
                break
            try:
                kind, result = self._results.get(timeout=remaining)
            except queue.Empty:
                continue
            if kind == "reason":
                self.reason_in_flight = False
                self._add_usage(result.usage)
                continue
            if result.attempt.id not in pending:
                continue
            del pending[result.attempt.id]
            self.active.pop(result.attempt.id, None)
            self._add_usage(result.usage)
            self._record_canceled_attempt(result)
        if self.reason_in_flight:
            try:
                kind, result = self._results.get(timeout=drain)
            except queue.Empty:
                kind, result = "", None
            if kind == "reason":
                self.reason_in_flight = False
                self._add_usage(result.usage)

    def _record_canceled_attempt(self, result: AttemptResult) -> None:
        result.attempt.phase = IntentAttemptPhase.CANCELLED
        result.attempt.finished_at = self._now()
        if result.err is not None:
            result.attempt.error = self.writer.redactor.redact(str(result.err))
        self._record_canceled_slot(
            ActiveSlot(intent=result.intent, attempt=result.attempt)
        )

    def _record_canceled_slot(self, slot: ActiveSlot) -> None:
        now = self._now()
        attempt = slot.attempt
        attempt.phase = IntentAttemptPhase.CANCELLED
        attempt.finished_at = now
        board = self.writer.board_snapshot()
        entries = self._canceled_attempt_entries(
            board,
            attempt.id,
            attempt.intent_id,
            "run canceled before conclusion",
            now,
        )
        try:
            self.writer.append(now, *entries)
        except (ErrRunClosed, TerminalRun):
            return
        except BaseException as err:  # noqa: BLE001 - teardown noise
            self.set_control_error(err)

    # -- cleanup / finish ------------------------------------------------

    def _cleanup_sessions(self) -> list[BaseException]:
        errors: list[BaseException] = []
        for session_id in list(self.session_ids):
            session = self.sessions.get(session_id)
            if session is None:
                continue
            try:
                session.abort()
            except BaseException as err:  # noqa: BLE001 - teardown boundary
                errors.append(ControllerError(f"abort session {session_id}: {err}"))
            try:
                session.close()
            except BaseException as err:  # noqa: BLE001 - teardown boundary
                errors.append(ControllerError(f"close session {session_id}: {err}"))
        return errors

    def _cleanup_target(self) -> list[BaseException]:
        if not self.target_owned or self.spec.provisioner is None:
            return []
        self.target_owned = False
        try:
            self.spec.provisioner.close(self.target)
        except BaseException as err:  # noqa: BLE001 - teardown boundary
            return [ControllerError(f"close target: {err}")]
        return []

    def _finish(self) -> None:
        self._stop_work()
        teardown = self._cleanup_sessions() + self._cleanup_target()
        if teardown:
            self._set_cleanup_error(_join_errors(teardown))
        # Look for the objective artefact the agent may have produced without
        # archiving it. Harvest adds evidence and a claim; whether it counts is
        # still the verifier's call.
        try:
            found = harvest_objective(self)
        except BaseException as err:  # noqa: BLE001 - teardown boundary
            self._set_cleanup_error(ControllerError(f"harvest: {err}"))
        else:
            if found > 0:
                self.goal_candidate = True
        outcome, verdict, error_text, _decision_err = self._decide()
        if outcome == Outcome.SUCCEEDED and (
            verdict is None or not verdict.success
        ):
            outcome = Outcome.FAILED
            error_text = "success requires a successful graph or verifier verdict"
            _decision_err = ControllerError(error_text)
        # A non-success outcome may never advertise a successful verdict.
        if outcome != Outcome.SUCCEEDED and verdict is not None and verdict.success:
            verdict = None
        try:
            self._persist_terminal(outcome, verdict, error_text)
        except BaseException:
            self.context.verdict = None
            raise
        self.context.verdict = _redacted_verdict(self.writer.redactor, verdict)
        self.cancel()

    def _decide(self) -> tuple[str, Optional[Verdict], str, Optional[BaseException]]:
        error = self.control_error()
        if error is not None:
            return Outcome.FAILED, None, str(error), error
        breach = self.budget_error()
        if breach is not None:
            return Outcome.FAILED, None, str(breach), breach
        if self.stop.is_set():
            # No run wall-time in this port, so cancellation is always an
            # operator cancel rather than a deadline.
            cancel_error = ControllerError("run canceled")
            return Outcome.CANCELLED, None, "run canceled", cancel_error
        if self.timed_out:
            judged = objective_module.judge_on_timeout(self)
            if judged is not None:
                return judged
            timeout_error = ControllerError("run wall time exceeded")
            return Outcome.TIMED_OUT, None, "run wall time exceeded", timeout_error
        if self.stagnated:
            if self.objective.accepted > 0:
                return (
                    Outcome.FAILED,
                    None,
                    f"partial {self.objective.accepted}/{self.objective.total}: "
                    "the Run stopped before the objective was complete",
                    None,
                )
            return (
                Outcome.STAGNATED,
                None,
                "run stagnated without proving its goals or obtaining a verifier verdict",
                None,
            )
        if self.goal_candidate:
            return self._verify()
        # Teardown failures only explain a Run that has nothing else to say.
        cleanup = self.cleanup_error()
        if cleanup is not None:
            return Outcome.FAILED, None, str(cleanup), cleanup
        error = ControllerError("run ended without a goal candidate")
        return Outcome.FAILED, None, str(error), error

    # -- verification ------------------------------------------------------

    def _verify(self) -> tuple[str, Optional[Verdict], str, Optional[BaseException]]:
        state = self.writer.state_snapshot()
        try:
            if state.phase == Phase.RUNNING:
                self.writer.advance(
                    Transition(kind=TransitionKind.GOAL_CANDIDATE, at=self._now())
                )
                state = self.writer.state_snapshot()
            elif state.phase != Phase.VERIFYING:
                raise ControllerError(
                    f"run cannot verify from phase {state.phase!r}"
                )
            if not state.goal_candidate:
                raise ControllerError("verification requires a goal candidate")
        except HarnessError as err:
            return Outcome.FAILED, None, str(err), err
        board = self.writer.board_snapshot()
        if board.goals_met():
            level, claims = _graph_verification(board)
            verdict = Verdict(
                authority=VerdictAuthority.GRAPH,
                success=True,
                score=100,
                level=level,
                claims=claims,
                message="every goal is met by an evidenced prove_goal",
            )
            # Board metadata cannot detect a deleted or tampered artifact blob,
            # so reopen and re-hash the evidence every proving edge cites.
            try:
                self._verify_proof_artifacts(board)
            except HarnessError as err:
                return Outcome.FAILED, None, str(err), err
            if self.spec.verifier is not None:
                ok, verifier_verdict, message, verifier_err = (
                    self._run_optional_verifier()
                )
                if verifier_err is not None:
                    return Outcome.FAILED, None, message or str(verifier_err), verifier_err
                if not ok:
                    return Outcome.FAILED, verifier_verdict, message, None
            try:
                validate_success_verdict_with_policy(
                    verdict, self.policy.min_level_for_success()
                )
            except HarnessError as err:
                # Keep the level and the reason, drop the success claim.
                verdict.success = False
                verdict.message = str(err)
                return Outcome.FAILED, verdict, str(err), None
            try:
                self.writer.append(
                    self._now(),
                    Entry(
                        RecordType.VERIFIER_COMPLETED,
                        {
                            "verdict_sha256": _verdict_digest(verdict),
                            "duration_ms": 0,
                        },
                    ),
                )
            except HarnessError as err:
                return Outcome.FAILED, None, str(err), err
            return Outcome.SUCCEEDED, verdict, "", None

        if self.spec.verifier is None:
            message = "goals are not proven and no verifier is configured"
            return Outcome.FAILED, None, message, ControllerError(message)
        if self.cached_verdict is None:
            try:
                self.writer.append(
                    self._now(), Entry(RecordType.VERIFIER_STARTED, {})
                )
            except HarnessError as err:
                return Outcome.FAILED, None, str(err), err
        try:
            artifacts = self._list_artifacts()
        except HarnessError as err:
            return Outcome.FAILED, None, str(err), err
        try:
            evidence_dir, cleanup = self.runner.workspace.materialize_evidence(
                self.root, artifacts, self._open_artifact
            )
        except BaseException as err:  # noqa: BLE001 - adapter boundary
            return Outcome.FAILED, None, str(err), err
        try:
            started = self._now()
            if self.cached_verdict is not None:
                # The objective check already asked the arena; asking again
                # would spend a second submission for the same evidence.
                verdict = copy.deepcopy(self.cached_verdict)
                verify_err: Optional[BaseException] = None
            else:
                verdict, verify_err = self._verify_safe(
                    VerifyRequest(
                        run_id=self.id,
                        task=self.manifest.task,
                        target=self.target,
                        evidence_dir=evidence_dir,
                        claims=list(board.claims),
                    )
                )
            duration_ms = int((self._now() - started).total_seconds() * 1000)
            verdict_sha = ""
            if verify_err is None and verdict is not None:
                verdict.authority = VerdictAuthority.VERIFIER
                verdict_sha = _verdict_digest(verdict)
            try:
                self.writer.append(
                    self._now(),
                    Entry(
                        RecordType.VERIFIER_COMPLETED,
                        {
                            "verdict_sha256": verdict_sha,
                            "duration_ms": duration_ms,
                        },
                    ),
                )
            except HarnessError as err:
                return Outcome.FAILED, None, str(err), err
        finally:
            if cleanup is not None:
                try:
                    cleanup()
                except Exception:  # noqa: BLE001 - best effort
                    pass
        if self.stop.is_set():
            cancel_error = ControllerError("run canceled")
            return Outcome.CANCELLED, None, "run canceled", cancel_error
        if verify_err is not None:
            return Outcome.FAILED, None, str(verify_err), verify_err
        if verdict is None:
            error = ControllerError("verifier returned no verdict")
            return Outcome.FAILED, None, str(error), error
        if verdict.success:
            try:
                validate_success_verdict_with_policy(
                    verdict, self.policy.min_level_for_success()
                )
            except HarnessError as err:
                verdict.success = False
                verdict.message = str(err)
                return Outcome.FAILED, verdict, str(err), None
            return Outcome.SUCCEEDED, verdict, "", None
        message = str(verdict.message or "").strip()
        if not message:
            message = "verifier did not confirm the goal"
        return Outcome.FAILED, verdict, message, None

    def _verify_safe(
        self, request: VerifyRequest
    ) -> tuple[Optional[Verdict], Optional[BaseException]]:
        try:
            if self.spec.verifier is None:
                raise ControllerError("verifier is required")
            return self.spec.verifier.verify(request), None
        except (KeyboardInterrupt, SystemExit):
            raise
        except HarnessError as err:
            return None, err
        except BaseException as err:  # noqa: BLE001 - panic boundary
            return None, capture_panic(err)

    def _run_optional_verifier(
        self,
    ) -> tuple[bool, Optional[Verdict], str, Optional[BaseException]]:
        """Run the configured verifier as a required negative check.

        Any error, timeout or refusal fails the Run; only a clean confirmation
        lets the graph verdict stand.
        """
        if self.cached_verdict is not None:
            cached = copy.deepcopy(self.cached_verdict)
            return cached.success, cached, "", None
        try:
            artifacts = self._list_artifacts()
        except BaseException as err:  # noqa: BLE001 - adapter boundary
            return False, None, "list verifier evidence: " + str(err), err
        try:
            evidence_dir, cleanup = self.runner.workspace.materialize_evidence(
                self.root, artifacts, self._open_artifact
            )
        except BaseException as err:  # noqa: BLE001 - adapter boundary
            return False, None, "materialize verifier evidence: " + str(err), err
        try:
            try:
                self.writer.append(
                    self._now(), Entry(RecordType.VERIFIER_STARTED, {})
                )
            except HarnessError as err:
                return False, None, str(err), err
            started = self._now()
            verdict, verify_err = self._verify_safe(
                VerifyRequest(
                    run_id=self.id,
                    task=self.manifest.task,
                    target=self.target,
                    evidence_dir=evidence_dir,
                    claims=list(self.writer.board_snapshot().claims),
                )
            )
            duration_ms = int((self._now() - started).total_seconds() * 1000)
            digest = ""
            if verify_err is None and verdict is not None:
                verdict.authority = VerdictAuthority.VERIFIER
                digest = _verdict_digest(verdict)
            try:
                self.writer.append(
                    self._now(),
                    Entry(
                        RecordType.VERIFIER_COMPLETED,
                        {"verdict_sha256": digest, "duration_ms": duration_ms},
                    ),
                )
            except HarnessError as err:
                return False, None, str(err), err
        finally:
            if cleanup is not None:
                try:
                    cleanup()
                except Exception:  # noqa: BLE001 - best effort
                    pass
        if self.stop.is_set():
            return False, None, "run canceled", ControllerError("run canceled")
        if verify_err is not None:
            return False, None, str(verify_err), verify_err
        if verdict is None:
            return False, None, "verifier returned no verdict", ControllerError(
                "verifier returned no verdict"
            )
        if not verdict.success:
            message = str(verdict.message or "").strip()
            if not message:
                message = "optional verifier did not confirm the graph verdict"
            return False, verdict, message, None
        return True, verdict, "", None

    def run_optional_verifier(
        self,
    ) -> tuple[bool, Optional[Verdict], str, Optional[BaseException]]:
        """Public spelling used by :mod:`red_harness.kernel.objective`."""
        return self._run_optional_verifier()

    # -- artifact access ---------------------------------------------------

    def _list_artifacts(self) -> list[Any]:
        store = self.runner.store
        for name in ("list_artifacts", "artifacts"):
            method = getattr(store, name, None)
            if callable(method):
                return list(method(self.id))
        raise ControllerError("store does not implement artifact listing")

    def _open_artifact(self, digest: str) -> Any:
        store = self.runner.store
        for name in ("open_artifact", "open"):
            method = getattr(store, name, None)
            if callable(method):
                return method(digest)
        raise ControllerError("store does not implement artifact reading")

    def _verify_proof_artifacts(self, board: Any) -> None:
        for artifact in board.proven_artifacts():
            self._verify_artifact(artifact)

    def _verify_artifact(self, artifact: Any) -> None:
        if not artifact.sha256:
            raise ControllerError(f"proof artifact {artifact.id} has no sha256")
        try:
            reader = self._open_artifact(artifact.sha256)
        except HarnessError:
            raise
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise ControllerError(
                f"open proof artifact {artifact.id}: {err}"
            ) from err
        try:
            data = reader.read()
        except Exception as err:  # noqa: BLE001 - adapter boundary
            raise ControllerError(
                f"read proof artifact {artifact.id}: {err}"
            ) from err
        finally:
            try:
                reader.close()
            except Exception:  # noqa: BLE001 - best effort
                pass
        digest = sha256_hex(data)
        if digest != artifact.sha256:
            raise ControllerError(
                f"verify proof artifact {artifact.id}: content hash {digest} "
                f"does not match metadata {artifact.sha256}"
            )
        if artifact.size and artifact.size != len(data):
            raise ControllerError(
                f"verify proof artifact {artifact.id}: content size {len(data)} "
                f"does not match metadata {artifact.size}"
            )

    def _persist_terminal(
        self, outcome: str, verdict: Optional[Verdict], error_text: str
    ) -> None:
        extra: list[Entry] = []
        cleanup = self.cleanup_error()
        if cleanup is not None:
            extra.append(
                Entry(
                    RecordType.CLEANUP_FAILED,
                    {
                        "error": self.writer.redactor.redact(str(cleanup)),
                        "at": self._now(),
                    },
                )
            )
        self.writer.finalize(self._now(), outcome, error_text, verdict, *extra)

    # -- requests / strategies / probes ------------------------------------

    def _reason_request(self, board: Any, free_slots: int) -> ReasonRequest:
        intents = [
            intent
            for intent in board.intents
            if intent.state in (IntentState.OPEN, IntentState.CLAIMED)
        ]
        goals = [node for node in board.nodes if node.kind == NodeKind.GOAL]
        claims, candidates, dropped = _bounded_claims(board.claims, self.policy)
        self._record_truncation("reason", candidates, len(claims), dropped)
        facts = _bounded_facts(board.observations)
        graph_candidates, graph_kept, graph_dropped = graph_context_counts(board.nodes)
        self._record_truncation(
            "graph:reason", graph_candidates, graph_kept, graph_dropped
        )
        can_create = free_slots > 0
        proposal_limit = self.policy.exploration.max_proposals
        if proposal_limit > 0:
            can_create = True
        predictions: list[Any] = []
        if self.retriever is not None:
            try:
                predictions = self.retriever.retrieve(
                    objective=self.manifest.task.objective,
                    facts=facts,
                    limit=2,
                )
            except BaseException:  # noqa: BLE001 - advisory only, never fatal
                predictions = []
        return ReasonRequest(
            task=self.manifest.task,
            target=self.target,
            claims=claims,
            intents=intents,
            facts=facts,
            goals=goals,
            free_slots=free_slots,
            proposal_limit=proposal_limit,
            scope=self.manifest.scope,
            objective=objective_module.objective_status(self),
            recent_failures=list(self.recent_failures),
            can_create_intent=can_create,
            board_revision=board.revision,
            policy=self.policy,
            nodes=list(board.nodes),
            edges=list(board.edges),
            predictions=predictions,
        )

    def _explore_request(self, intent: Intent, session_id: str) -> ExploreRequest:
        board = self.writer.board_snapshot()
        claims, candidates, dropped = _bounded_claims(board.claims, self.policy)
        self._record_truncation(
            "explore:" + intent.id, candidates, len(claims), dropped
        )
        graph_candidates, graph_kept, graph_dropped = graph_context_counts(board.nodes)
        self._record_truncation(
            "graph:explore:" + intent.id, graph_candidates, graph_kept, graph_dropped
        )
        return ExploreRequest(
            task=self.manifest.task,
            target=self.target,
            intent=intent,
            claims=claims,
            budget=AttemptBudget(
                max_tool_calls=self.policy.exploration.max_tool_calls_per_attempt,
                max_wall_time=self.policy.exploration.max_wall_time_per_attempt,
            ),
            workspace_dir=self.dirs.session_dir(session_id),
            max_report_bytes=self.policy.evidence.max_report_bytes,
            board_revision=board.revision,
            nodes=list(board.nodes),
            edges=list(board.edges),
        )

    def _reason_strategy(self) -> Any:
        if self.spec.reason_strategy is not None:
            return self.spec.reason_strategy
        return default_reason_strategy()

    def _explore_strategy(self) -> Any:
        if self.spec.explore_strategy is not None:
            return self.spec.explore_strategy
        return default_explore_strategy()

    def _record_truncation(
        self, where: str, candidates: int, kept: int, dropped: int
    ) -> None:
        """Journal dropped context; silent truncation hid a worker's missing trail."""
        if dropped <= 0:
            return
        try:
            self.writer.append(
                self._now(),
                Entry(
                    RecordType.CONTEXT_TRUNCATED,
                    {
                        "context": where,
                        "candidates": candidates,
                        "kept": kept,
                        "dropped": dropped,
                    },
                ),
            )
        except BaseException:  # noqa: BLE001 - audit append is best effort
            return

    def _event_sink(self) -> Any:
        def sink(native_type: str, data: Any) -> None:
            if native_type in _STREAMING_EVENTS:
                return
            payload: dict[str, Any] = {"native_type": native_type}
            decoded = _decode_event_data(native_type, data)
            if decoded is not None:
                payload["data"] = decoded
            try:
                self.writer.append(
                    self._now(), Entry(RecordType.AGENT_EVENT, payload)
                )
            except (ErrRunClosed, TerminalRun):
                return
            except BaseException as err:  # noqa: BLE001 - persistence boundary
                self.set_control_error(err)
                raise

        return sink

    def _stop_probe(self, session_id: str) -> Optional[Any]:
        relative = str(self.policy.exploration.stop_signal_file or "").strip()
        if not relative:
            return None
        directory = self.dirs.session_dir(session_id)

        def probe() -> bool:
            path = os.path.join(directory, relative)
            try:
                return os.path.isfile(path) and os.path.getsize(path) > 0
            except OSError:
                return False

        return probe

    # -- hint --------------------------------------------------------------

    def _ingest_hint(self) -> None:
        """Record operator guidance as a hint node, once per distinct content."""
        relative = str(self.policy.exploration.hint_file or "").strip()
        if not relative:
            return
        clean = os.path.normpath(relative)
        if (
            os.path.isabs(clean)
            or clean == ".."
            or clean.startswith(".." + os.sep)
        ):
            raise ControllerError(f"hint file {relative!r} escapes the run directory")
        path = os.path.join(self.dirs.root(), clean)
        try:
            with open(path, "rb") as handle:
                data = handle.read()
        except FileNotFoundError:
            return
        except OSError as err:
            raise ControllerError(f"read hint file: {err}") from err
        text = data.decode("utf-8", errors="replace").strip()
        if not text or text == self.hint_seen:
            return
        node_id = self.writer.entity("hint")
        now = self._now()
        node = Node(
            id=node_id,
            run_id=self.id,
            kind=NodeKind.HINT,
            state=NodeState.ACTIVE,
            payload=_json_object({"description": _truncate(text, 4 << 10)}),
            created_at=now,
            updated_at=now,
        )
        self.writer.append(
            now, Entry(RecordType.NODE_CREATED, {"node": dataclass_dict(node)})
        )
        self.hint_seen = text

    # -- planner wake-up ---------------------------------------------------

    def _planner_has_new_input(self) -> bool:
        if _situation_signature(self.writer.board_snapshot()) != self.planned_situation:
            return True
        heartbeat = self.policy.exploration.planner_heartbeat
        if heartbeat <= 0 or self.last_planned_at is None:
            return False
        return (self._now() - self.last_planned_at).total_seconds() >= heartbeat

    # -- result delivery ---------------------------------------------------

    def _deliver(self, item: tuple[str, Any]) -> None:
        """Hand a result to the loop. Never drop it while the Run is live.

        A dropped result leaves its slot in ``active`` forever, and the loop's
        exit condition requires ``active`` to be empty. The queue is buffered
        for every live attempt plus a finalization race; the bounded retry only
        applies once the Run is already being torn down.
        """
        try:
            self._results.put(item, timeout=0.05)
            return
        except queue.Full:
            pass
        if not self.stop.is_set():
            while not self.stop.is_set():
                try:
                    self._results.put(item, timeout=0.1)
                    return
                except queue.Full:
                    continue
        try:
            self._results.put(item, timeout=2.0)
        except queue.Full:
            # Last resort during teardown; the loop is already exiting.
            pass

    # -- errors ------------------------------------------------------------

    def set_control_error(self, error: Optional[BaseException]) -> None:
        if error is None or isinstance(error, (ErrRunClosed, TerminalRun)):
            return
        with self._err_lock:
            self._control_err = _join_errors([self._control_err, error])
        self.cancel()

    def control_error(self) -> Optional[BaseException]:
        with self._err_lock:
            return self._control_err

    def cleanup_error(self) -> Optional[BaseException]:
        with self._err_lock:
            return self._cleanup_err

    def _set_cleanup_error(self, error: Optional[BaseException]) -> None:
        """Record teardown noise without cancelling the Run or changing outcome."""
        if error is None:
            return
        with self._err_lock:
            self._cleanup_err = _join_errors([self._cleanup_err, error])

    def _set_budget_error(self, error: Optional[BaseException]) -> None:
        if error is None:
            return
        with self._err_lock:
            if self._budget_err is None:
                self._budget_err = error

    def budget_error(self) -> Optional[BaseException]:
        with self._err_lock:
            return self._budget_err

    # -- misc --------------------------------------------------------------

    def _compute_run_deadline(self) -> Optional[float]:
        wall_time = float(getattr(self.policy.budget, "wall_time", 0.0) or 0.0)
        if wall_time <= 0:
            return None
        state = self.writer.state_snapshot()
        started = state.started_at or self._now()
        return started.timestamp() + wall_time

    def _run_deadline_passed(self) -> bool:
        if self.run_deadline is None:
            return False
        return self._now().timestamp() >= self.run_deadline

    def _now(self) -> datetime:
        clock = self.runner.clock
        if clock is None:
            raise ControllerError("controller clock is required")
        return _utc(clock.now())

    def _worker_error(self, error: BaseException) -> BaseException:
        if isinstance(error, PanicError):
            return error
        if isinstance(
            error, (KeyboardInterrupt, SystemExit, HarnessError, OSError, MissingReport)
        ):
            if isinstance(error, (KeyboardInterrupt, SystemExit)):
                return capture_panic(error)
            return error
        from ..engine.turn import AgentUnavailable

        if isinstance(error, AgentUnavailable):
            return error
        return capture_panic(error)


# --- module helpers -----------------------------------------------------------


def budget_breach(budget: Any, used: Usage) -> Optional[BaseException]:
    total_tokens = used.total_tokens
    if total_tokens == 0:
        total_tokens = used.input_tokens + used.output_tokens
    if budget.max_tokens > 0 and total_tokens > budget.max_tokens:
        return ControllerError(
            f"token budget exceeded: {total_tokens} > {budget.max_tokens}"
        )
    if budget.max_model_calls > 0 and used.model_calls > budget.max_model_calls:
        return ControllerError(
            f"model call budget exceeded: {used.model_calls} > {budget.max_model_calls}"
        )
    if budget.max_tool_calls > 0 and used.tool_calls > budget.max_tool_calls:
        return ControllerError(
            f"tool call budget exceeded: {used.tool_calls} > {budget.max_tool_calls}"
        )
    if budget.max_cost_usd > 0 and used.cost_usd > budget.max_cost_usd:
        return ControllerError(
            f"cost budget exceeded: {used.cost_usd:.4f} > {budget.max_cost_usd:.4f}"
        )
    return None


def _situation_signature(board: Any) -> str:
    findings = 0
    hints = 0
    met_goals = 0
    total_goals = 0
    settled = 0
    for claim in board.claims:
        if claim.kind in (ClaimKind.FINDING, ClaimKind.NEGATIVE):
            findings += 1
    for attempt in board.attempts:
        if attempt.phase != IntentAttemptPhase.RUNNING:
            settled += 1
    for node in board.nodes:
        if node.kind == NodeKind.HINT:
            hints += 1
        elif node.kind == NodeKind.GOAL:
            total_goals += 1
            if node.state == NodeState.MET:
                met_goals += 1
    return (
        f"findings={findings} hints={hints} goals={met_goals}/{total_goals} "
        f"settled={settled}"
    )


def _node_has_provenance(board: Any, node: Node) -> bool:
    claim_id = node_claim_id(node)
    if not claim_id:
        return False
    _index, claim = board.find_claim(claim_id)
    if claim is None:
        return False
    return bool(claim.observation_ids or claim.artifact_ids)


def _claim_has_confirmed_evidence_node(board: Any, claim_id: str) -> bool:
    for node in board.nodes:
        if node.kind not in (NodeKind.FACT, NodeKind.FINDING):
            continue
        if node.state != NodeState.CONFIRMED:
            continue
        if node_claim_id(node) != claim_id:
            continue
        if _node_has_provenance(board, node):
            return True
    return False


def _graph_verification(board: Any) -> tuple[int, list[ClaimVerdict]]:
    """Derive the evidence level of an in-graph success.

    A claim backed by archived artifacts is "observed"; a claim with
    observations but no artifacts is only "executed". The verdict takes the
    weakest proving claim, so one thin proof cannot be averaged away by
    stronger ones.
    """
    level = VerificationLevel.NONE
    first = True
    seen: set[str] = set()
    nodes = {node.id: node for node in board.nodes}
    claims_by_id = {claim.id: claim for claim in board.claims}
    claims: list[ClaimVerdict] = []
    for edge in board.edges:
        if edge.rel != EdgeRel.PROVES:
            continue
        node = nodes.get(edge.from_id)
        if node is None:
            continue
        claim_id = node_claim_id(node)
        if not claim_id or claim_id in seen:
            continue
        seen.add(claim_id)
        claim_level = VerificationLevel.NONE
        claim = claims_by_id.get(claim_id)
        if claim is not None:
            if claim.artifact_ids and claim.observation_ids:
                claim_level = VerificationLevel.OBSERVED
            elif claim.observation_ids:
                claim_level = VerificationLevel.EXECUTED
        claims.append(
            ClaimVerdict(claim_id=claim_id, level=claim_level, note="graph proof")
        )
        if first or claim_level < level:
            level = claim_level
            first = False
    return level, claims


def _verdict_digest(verdict: Verdict) -> str:
    try:
        return sha256_hex(canonical_json(verdict))
    except (TypeError, ValueError):
        return ""


def _referenced_observations(report: Any) -> list[Any]:
    if report.claim is None or not report.claim.observation_refs:
        return []
    by_id = {observation.local_id: observation for observation in report.observations}
    return [
        by_id[reference]
        for reference in report.claim.observation_refs
        if reference in by_id
    ]


def _bounded_claims(claims: list[Claim], policy: Any) -> tuple[list[Claim], int, int]:
    """Bound the claim context and report what was dropped.

    The operator's ``max_board_items`` is honoured, not clamped to a constant.
    """
    limit = policy.context.max_board_items
    if limit <= 0:
        limit = 64
    out: list[Claim] = []
    for claim in claims:
        if claim.kind in (ClaimKind.ORIGIN, ClaimKind.GOAL):
            out.append(claim)
    for claim in claims:
        if len(out) >= limit:
            break
        if claim.kind in (ClaimKind.ORIGIN, ClaimKind.GOAL):
            continue
        out.append(claim)
    used = 0
    bounded: list[Claim] = []
    max_bytes = policy.context.max_board_bytes
    for claim in out:
        clone = copy.deepcopy(claim)
        clone.description = _truncate(clone.description, policy.context.max_claim_bytes)
        cost = len(clone.description.encode("utf-8")) + len(clone.id.encode("utf-8")) + 32
        if len(bounded) >= 2 and max_bytes > 0 and used + cost > max_bytes:
            continue
        used += cost
        bounded.append(clone)
    return bounded, len(out), len(out) - len(bounded)


_MAX_REASON_FACTS = 32


def _bounded_facts(observations: list[Any]) -> list[Any]:
    """Project observation facts into the planner context, bounded."""
    out: list[Any] = []
    for observation in observations:
        for fact in observation.facts:
            if len(out) >= _MAX_REASON_FACTS:
                return out
            clone = copy.deepcopy(fact)
            clone.value = _truncate(clone.value, MAX_FACT_VALUE_BYTES)
            out.append(clone)
    return out


def _truncate(value: str, limit: int) -> str:
    """Go ``truncate``: byte-length pre-check, then a rune-count cut."""
    if limit <= 0 or len(value.encode("utf-8")) <= limit:
        return value
    if len(value) <= limit:
        return value
    return value[:limit]


def _json_object(value: Any) -> Any:
    """Canonical JSON object (Go ``json.RawMessage``) for an opaque payload."""
    return json.loads(canonical_json(value).decode("utf-8"))


def _decode_event_data(native_type: str, data: Any) -> Any:
    if data is None or data == b"" or data == "":
        return None
    if isinstance(data, (bytes, bytearray)):
        try:
            return json.loads(bytes(data).decode("utf-8"))
        except (ValueError, UnicodeError) as err:
            raise ControllerError(
                f"decode agent event {native_type!r}: {err}"
            ) from err
    if isinstance(data, str):
        try:
            return json.loads(data)
        except ValueError:
            return data
    return data


def _redacted_verdict(redactor: Any, verdict: Optional[Verdict]) -> Optional[Verdict]:
    if verdict is None:
        return None
    out = copy.deepcopy(verdict)
    out.message = redactor.redact(out.message or "")
    if out.evidence is not None and len(out.evidence) > 0:
        out.evidence = _redact_evidence(redactor, out.evidence)
    return out


def _join_errors(errors: list[Optional[BaseException]]) -> Optional[BaseException]:
    present = [error for error in errors if error is not None]
    if not present:
        return None
    if len(present) == 1:
        return present[0]
    return ControllerError("; ".join(str(error) for error in present))


def _call_or_none(target: Any, name: str) -> Any:
    method = getattr(target, name, None)
    if not callable(method):
        return None
    try:
        return method()
    except Exception:  # noqa: BLE001 - optional adapter surface
        return None

"""Planner turns: proposals, proofs and the open-intent frontier."""

from __future__ import annotations

import threading
from datetime import datetime
from typing import Any, Optional

from ..core import (
    ClaimKind,
    HarnessError,
    Intent,
    IntentState,
    NodeKind,
    NodeState,
    TerminalRun,
    Usage,
    validate_intent,
    validate_reason_report,
)
from ..core.agent import TurnLimits
from ..core.blackboard import AttemptBudget, ExploreRequest, ReasonRequest
from ..engine.explore import default_explore_strategy
from ..engine.graph_render import graph_context_counts
from ..engine.reason import default_reason_strategy
from ..engine.turn import run_agent_turn
from ..intentest.dag import BOOTSTRAP_FACT, FactIntentDAG, verified_fact_ids
from ..intentest.scheduler import TaskKind
from ..journal import RecordType, dataclass_dict
from . import objective as objective_module
from .controller_support import (
    _bounded_claims,
    _bounded_facts,
    _claim_has_confirmed_evidence_node,
    _node_has_provenance,
    _situation_signature,
    _truncate,
)
from .controller_types import ControllerError, ReasonResult
from .entries import Entry
from .safego import is_panic
from .writer import ErrRunClosed, usage_delta


class _ReasonMixin:
    """Planner turns: proposals, proofs and the open-intent frontier."""

    # -- reason ------------------------------------------------------------
    def _start_reason(self) -> None:
        if self.reason_in_flight:
            return
        if self._preflight_budget():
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
                        # The paper schedules three task kinds. Recording which
                        # one this turn is makes the bootstrap round visible
                        # instead of inferring it from an empty frontier.
                        "task_kind": self._reason_task_kind(board),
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
            self.writer.mark_goal_candidate(
                self._now(),
                Entry(RecordType.REASON_COMPLETED, {"goal_candidate": True}),
            )
            self.goal_candidate = True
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
            self.writer.mark_goal_candidate(
                self._now(),
                Entry(RecordType.REASON_COMPLETED, {"goal_candidate": True}),
            )
            self.goal_candidate = True
            return

        now = self._now()
        entries: list[Entry] = []
        intent_ids: list[str] = []
        denied = 0
        # The fact-intent DAG gate: an Intent may only be triggered by a
        # confirmed fact/finding. Without this, target text that reached the
        # planner could authorise its own follow-up action.
        dag = FactIntentDAG(board.nodes, board.edges)
        claim_ids = {claim.id for claim in board.claims}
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
            reason, pins = self._admit_intent(candidate)
            if reason:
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
            # The prompt renders the origin fact as bare ``origin`` in the
            # source list but every other entity carries the run-id prefix in
            # the graph section, so a planner can reasonably write
            # ``<run-id>:origin``. That id does not exist, and rejecting it
            # three times stagnated a Run that had a usable proposal. Normalize
            # the plan text to the ids the board actually holds instead of
            # spending the failure budget on a naming difference.
            intent.from_claim_ids = [
                self._canonical_claim_id(board, claim_id, claim_ids)
                for claim_id in intent.from_claim_ids
            ]
            for claim_id in intent.from_claim_ids:
                if not self._claim_exists(claim_ids, claim_id):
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
            if pins:
                self._pins[intent.id] = pins
                entries.append(self._pin_entry(intent, pins))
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
        # Feed the refusal back into the next Reason prompt. The board is
        # unchanged by a rejected report, so without this the planner re-reads
        # the same situation and repeats the same mistake until the failure
        # budget ends the Run.
        if redacted:
            self.recent_failures.append(
                _truncate(f"report rejected: {redacted}", 240)
            )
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
        proven_goals = {proof.goal_id for proof in proofs}
        goal_nodes = [node for node in board.nodes if node.kind == NodeKind.GOAL]
        all_met = bool(goal_nodes) and all(
            node.state == NodeState.MET or node.id in proven_goals
            for node in goal_nodes
        )
        if all_met:
            self.writer.mark_goal_candidate(now, *entries)
            self._complete_open_intents(now)
        else:
            self.writer.append(now, *entries)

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
            # The same Intent is dispatched again after a failure, often to the
            # same session. Without the previous reason the retry re-reads the
            # same board and repeats the same mistake until the attempt budget
            # ends; the bench showed six to seven identical failures per
            # challenge. Only this Intent's own history is relevant, and the
            # kernel already bounds it.
            recent_failures=list(self.recent_failures),
        )

    def _reason_task_kind(self, board: Any) -> str:
        """``bootstrap`` until a fact exists beyond the origin fact."""
        if verified_fact_ids(board.nodes) <= {BOOTSTRAP_FACT}:
            return TaskKind.BOOTSTRAP
        return TaskKind.REASON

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

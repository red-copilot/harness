"""Lifecycle, provisioning, graph seeding and session setup."""

from __future__ import annotations

import queue
import threading
from datetime import datetime
from typing import Any, Optional

from ..core import (
    Claim,
    ClaimKind,
    EdgeRel,
    HarnessError,
    Intent,
    Node,
    NodeKind,
    NodeState,
    Phase,
    TargetBinding,
    TerminalRun,
    Transition,
    TransitionKind,
    _utc,
    target_fingerprint,
    validate_target_binding,
)
from ..engine.ports import ProvisionRequest, RuntimeRequest
from ..engine.turn import MissingReport
from ..journal import RecordType, dataclass_dict
from ..redaction import LogRecord
from .controller_support import (
    _call_or_none,
    _join_errors,
    _json_object,
    budget_configured,
    budget_preflight,
)
from .controller_types import ControllerError
from .entries import Entry
from .rate_limit import RATE_WINDOW
from .safego import PanicError, capture_panic
from .writer import ErrRunClosed


class _SetupMixin:
    """Lifecycle, provisioning, graph seeding and session setup."""

    # -- lifecycle ---------------------------------------------------------
    @property
    def stop(self) -> threading.Event:
        return self.context.cancel_event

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

        Resuming a crashed Run must not refill stagnation rounds, the
        reasoner-failure allowance or the partial-objective rounds, and a Run
        persisted as stagnated must not resume exploration.
        """
        self.goal_candidate = state.goal_candidate
        self.non_growth = state.non_growth_rounds
        self.reason_failures = state.reason_failures
        self.stagnated = state.stagnated
        self.stopped = state.stagnated
        self._seed_rate_limiter()
        self._seed_pins()
        self._restore_objective_state()
        self._restore_cached_verdict()

    def _restore_objective_state(self) -> None:
        """Carry the partial-objective round count across a restart.

        ``ObjectiveState`` is process memory. A crashed Run that comes back
        with ``rounds = 0`` gets a fresh partial-verifier allowance every time
        it restarts, so a verifier that never completes can keep the loop
        alive past the bound the policy set.
        """
        from . import objective as objective_module

        self.objective = objective_module.restore_objective_state(
            self.runner.store.events(self.id)
        )

    def _restore_cached_verdict(self) -> None:
        """Adopt only the latest integrity-checked optional-verifier snapshot."""
        from ..journal.verdict import decode_verdict, verdict_digest

        completed = next(
            (
                record
                for record in reversed(self.runner.store.events(self.id))
                if record.type == RecordType.VERIFIER_COMPLETED
            ),
            None,
        )
        if completed is None:
            return
        payload = completed.payload
        snapshot = payload.get("verdict") if isinstance(payload, dict) else None
        digest = payload.get("verdict_sha256") if isinstance(payload, dict) else None
        if not snapshot or not digest:
            return
        try:
            verdict = decode_verdict(snapshot)
            if verdict_digest(verdict) != digest:
                return
        except (HarnessError, ValueError, TypeError, OverflowError):
            return
        if verdict.success and verdict.complete is False:
            # A partial acceptance is not the verdict that stopped exploration;
            # caching it would hide new evidence from the verifier after resume.
            return
        self.cached_verdict = verdict

    def _seed_rate_limiter(self) -> None:
        """Carry dispatches from before a restart into the rate window.

        The limiter lives in memory; without this a resumed Run starts with an
        empty window and can dispatch again inside the same trailing minute
        even though ``max_rate_per_minute`` is documented as enforced. Attempt
        start times are the journal's record of the dispatches that counted.
        """
        scope = self.manifest.scope
        if scope is None or scope.max_rate_per_minute <= 0:
            return
        cutoff = _utc(self._now()) - RATE_WINDOW
        self.rate_limiter.seed(
            _utc(attempt.started_at)
            for attempt in self.writer.board_snapshot().attempts
            if attempt.started_at is not None
            and _utc(attempt.started_at) > cutoff
        )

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
        # A negative claim is a verified observation too ("port 22 is closed"),
        # so it stays a confirmed fact and may trigger a later Intent. What it
        # may not do is prove a goal: "nothing was found here" cannot be the
        # evidence that the flag was obtained. The polarity rides in the
        # payload and ``_validate_evidence_node`` reads it.
        node = Node(
            id=claim.id,
            run_id=self.id,
            kind=kind,
            state=NodeState.CONFIRMED,
            payload=_json_object(
                {
                    "claim_id": claim.id,
                    "description": claim.description,
                    "polarity": claim.kind,
                }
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
    def _claim_exists(claim_ids: set[str], claim_id: Any) -> bool:
        return isinstance(claim_id, str) and claim_id in claim_ids

    def _canonical_claim_id(
        self, board: Any, claim_id: str, claim_ids: set[str] | None = None
    ) -> str:
        """Map a prefixed reference back to the id the board stores.

        The bootstrap fact is ``origin`` with no run prefix, while every other
        entity id starts with the run id. A planner that writes the uniform
        ``<run_id>:origin`` form is naming a real fact with the wrong spelling;
        rewriting it is a parse fix, not an admission relaxation — an id that
        names nothing is still rejected.
        """
        if not isinstance(claim_id, str):
            # Model output is untrusted: a non-string "from" element must be
            # rejected by the caller as a nonexistent claim, not crash here.
            return claim_id
        if claim_ids is None:
            claim_ids = {claim.id for claim in board.claims}
        if claim_id in claim_ids:
            return claim_id
        prefix = f"{self.id}:"
        if claim_id.startswith(prefix):
            bare = claim_id[len(prefix):]
            if bare in claim_ids:
                return bare
        return claim_id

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
        for key in agent.env_from:
            if key in self.context.secret_env_snapshot:
                env[key] = self.context.secret_env_snapshot[key]
        for key in self.spec.secret_env:
            if key in self.context.secret_env_snapshot:
                env[key] = self.context.secret_env_snapshot[key]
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

    def _preflight_budget(self) -> bool:
        """Refuse the next dispatch when the budget cannot cover it (I11).

        Returns ``True`` when the Run was stopped. The refusal is recorded
        before the cancel so the journal explains why nothing was dispatched;
        the post-hoc ``budget_breach`` remains the hard stop for a call that
        overshoots its own estimate.
        """
        budget = self.policy.budget
        if not budget_configured(budget):
            return False
        error = budget_preflight(budget, self.writer.state_snapshot().usage)
        if error is None:
            return False
        now = self._now()
        self.writer.append(
            now,
            Entry(
                RecordType.BUDGET_REFUSED,
                {"error": str(error), "at": now},
            ),
        )
        self._set_budget_error(error)
        self.cancel()
        return True

    def budget_error(self) -> Optional[BaseException]:
        with self._err_lock:
            return self._budget_err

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

    def now(self) -> datetime:
        """Public clock reading for the helpers layered over the controller.

        :mod:`red_harness.kernel.objective` and :mod:`red_harness.kernel.harvest`
        are functions over the controller (the Go methods live on
        ``activeRun``); they must not reach into the private ``_now``.
        """
        return self._now()

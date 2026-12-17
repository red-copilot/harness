"""Intent admission and Executor attempt execution."""

from __future__ import annotations

import copy
import ipaddress
import os
import queue
import threading
import time
from datetime import datetime, timezone
from typing import Any, Optional

from ..core import (
    SCOPE_REASON_INVALID_TARGET,
    SCOPE_REASON_OUT_OF_SCOPE,
    SCOPE_REASON_TARGET_REBOUND,
    SCOPE_REASON_UNRESOLVED_TARGET,
    Claim,
    ClaimKind,
    FactProvenanceError,
    HarnessError,
    Intent,
    IntentAttempt,
    IntentAttemptPhase,
    IntentState,
    Node,
    NodeKind,
    NodeState,
    ResolvedTarget,
    TerminalRun,
    Usage,
    parse_scope_target,
    validate_claim,
)
from ..core.agent import TurnLimits
from ..engine.explore import run_explore_attempt
from ..intentest.scheduler import TaskKind
from ..journal import RecordType, dataclass_dict
from .controller_support import (
    _bounded_facts,
    _decode_event_data,
    _fact_context_counts,
    _json_object,
    _referenced_observations,
    _truncate,
    budget_breach,
)
from .controller_types import (
    _DEFAULT_DRAIN_TIMEOUT,
    _DEFAULT_SETTLE_GRACE,
    _STREAMING_EVENTS,
    ActiveSlot,
    AttemptResult,
    ControllerError,
)
from .entries import Entry, observation_entries
from .evidence import (
    ArtifactStoreError,
    EvidenceArchiveRequest,
    EvidenceArchiveSide,
    archive_evidence,
)
from .safego import is_panic
from .writer import ErrRunClosed, add_usage, usage_delta


def pins_from_journal(records: Any) -> dict[str, tuple[ResolvedTarget, ...]]:
    """Rebuild admission pins from ``intent.pinned`` records.

    The last record for an Intent wins. A record that cannot be decoded fails
    closed: dropping it would make the next resolution look like the first one.
    """
    restored: dict[str, tuple[ResolvedTarget, ...]] = {}
    for record in records:
        if getattr(record, "type", "") != RecordType.INTENT_PINNED:
            continue
        payload = getattr(record, "payload", None)
        if not isinstance(payload, dict):
            raise ControllerError("intent pin payload is not an object")
        intent_id = str(payload.get("intent_id") or "")
        raw_targets = payload.get("targets")
        if not intent_id or not isinstance(raw_targets, list) or not raw_targets:
            raise ControllerError(f"intent pin {intent_id!r} is malformed")
        restored[intent_id] = tuple(
            _pin_from_journal(intent_id, item) for item in raw_targets
        )
    return restored


def _pin_from_journal(intent_id: str, item: Any) -> ResolvedTarget:
    if not isinstance(item, dict):
        raise ControllerError(f"intent pin {intent_id!r} target is malformed")
    host = str(item.get("host") or "")
    addresses = item.get("addresses")
    if not host or not isinstance(addresses, list) or not addresses:
        raise ControllerError(f"intent pin {intent_id!r} target is malformed")
    try:
        port = int(item.get("port") or 0)
        parsed = tuple(str(address) for address in addresses)
        for address in parsed:
            ipaddress.ip_address(address)
        return ResolvedTarget(
            host=host,
            port=port,
            addresses=parsed,
            resolved_at=_pin_time(item.get("resolved_at")),
        )
    except (TypeError, ValueError) as err:
        raise ControllerError(f"intent pin {intent_id!r}: {err}") from err


def _pin_time(value: Any) -> datetime:
    if isinstance(value, datetime):
        if value.tzinfo is None:
            return value.replace(tzinfo=timezone.utc)
        return value
    if not isinstance(value, str) or not value:
        raise ValueError("resolved_at is required")
    text = value[:-1] + "+00:00" if value.endswith("Z") else value
    parsed = datetime.fromisoformat(text)
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed


class _AttemptsMixin:
    """Intent admission and Executor attempt execution."""

    # -- scope gate --------------------------------------------------------
    def _intent_targets(self, intent: Intent) -> list[str]:
        """The targets an Intent covers: its own, else the Run target's."""
        target = str(intent.target or "").strip()
        if target:
            return [target]
        return list(self.target.addresses) if self.target else []

    def _admit_intent(
        self, intent: Intent
    ) -> tuple[str, tuple[ResolvedTarget, ...]]:
        """Gate one proposal and pin any name it depends on.

        The lexical gate answers "does this name belong to the envelope".
        Resolution answers "where does this name currently point", and the
        second question is what an Executor will actually connect to. A name
        with no resolver fails closed: authorising a name we cannot resolve is
        authorising an unknown address.
        """
        scope = self.manifest.scope
        if scope is None:
            return "", ()
        if not self._intent_targets(intent):
            return SCOPE_REASON_OUT_OF_SCOPE, ()
        return self._pin_targets(intent)

    def _pin_targets(self, intent: Intent) -> tuple[str, tuple[ResolvedTarget, ...]]:
        # No envelope, no pin: the historical ungated path is unchanged, and
        # there is no authorisation decision for a resolution to contradict.
        scope = self.manifest.scope
        if scope is None:
            return "", ()
        now = self._now()
        pins: list[ResolvedTarget] = []
        for target in self._intent_targets(intent):
            try:
                host, port = parse_scope_target(target)
            except HarnessError:
                return SCOPE_REASON_INVALID_TARGET, ()
            try:
                ipaddress.ip_address(host)
            except ValueError:
                # A name: refuse a spelling outside the envelope before paying
                # for resolution, then hold the resolved addresses to it.
                decision = scope.check(target, intent.class_, now)
                if not decision.allow:
                    return decision.reason, ()
                if self.resolver is None:
                    return SCOPE_REASON_UNRESOLVED_TARGET, ()
                try:
                    addresses = tuple(str(a) for a in self.resolver(host, port) if a)
                except Exception:  # noqa: BLE001 - resolver failure fails closed
                    # Host control signals (KeyboardInterrupt/SystemExit) are not
                    # resolver failures and must keep propagating.
                    return SCOPE_REASON_UNRESOLVED_TARGET, ()
                if not addresses:
                    return SCOPE_REASON_UNRESOLVED_TARGET, ()
                pin = ResolvedTarget(
                    host=host, port=port, addresses=addresses, resolved_at=now
                )
                address_decision = scope.check_addresses(pin)
                if not address_decision.allow:
                    return address_decision.reason, ()
                pins.append(pin)
            else:
                # An IP literal cannot point anywhere else, so the lexical
                # gate is the whole decision.
                decision = scope.check(target, intent.class_, now)
                if not decision.allow:
                    return decision.reason, ()
        return "", tuple(pins)

    def _seed_pins(self) -> None:
        """Restore admission pins the journal already recorded.

        ``_pins`` is process memory. A resumed Run that treats a missing pin as
        "this resolution is the first one" dispatches a name that rebound while
        the process was dead. The pin is an admission fact, not board state, so
        it is read back from the journal rather than from the projection.
        """
        self._pins = pins_from_journal(self.runner.store.events(self.id))

    def _rebind_reason(
        self, intent: Intent, pins: tuple[ResolvedTarget, ...]
    ) -> str:
        """Refuse a dispatch whose name no longer points where it did."""
        stored = self._pins.get(intent.id)
        if not pins:
            return ""
        if stored is None:
            self._pins[intent.id] = pins
            return ""
        if len(stored) != len(pins):
            return SCOPE_REASON_TARGET_REBOUND
        # The lengths are compared above; ``strict=True`` states that pairing
        # invariant in the zip itself instead of leaving it implicit.
        for before, after in zip(stored, pins, strict=True):
            if before.host != after.host or before.port != after.port:
                return SCOPE_REASON_TARGET_REBOUND
            if before.changed(after):
                return SCOPE_REASON_TARGET_REBOUND
        return ""

    def _pin_entry(self, intent: Intent, pins: tuple[ResolvedTarget, ...]) -> Entry:
        return Entry(
            RecordType.INTENT_PINNED,
            {
                "intent_id": intent.id,
                "targets": [dataclass_dict(pin) for pin in pins],
            },
        )

    def _rate_allows(self, intent: Intent) -> bool:
        now = self._now()
        if self.rate_limiter.allow(now):
            return True
        self._record_rate_refusal(intent, now)
        return False

    def _record_rate_refusal(self, intent: Intent, now: datetime) -> None:
        """Record a refusal once per Intent per window; never abandon on it."""
        window = self.rate_limiter.window_index(now)
        if window != self._rate_window:
            self._rate_window = window
            self._rate_refusals.clear()
        if intent.id in self._rate_refusals:
            return
        self._rate_refusals.add(intent.id)
        self.writer.append(
            now,
            Entry(
                RecordType.SCOPE_RATE_LIMITED,
                {
                    "intent_id": intent.id,
                    "limit": self.rate_limiter.limit,
                    "retry_after": round(self.rate_limiter.retry_after(now), 3),
                    "at": now,
                },
            ),
        )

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

    def _deny_intent(self, intent: Intent, reason: str) -> None:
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

    # -- attempts ----------------------------------------------------------
    def _start_attempt(self, intent: Intent) -> None:
        # Feasibility first: resolving a target name is network I/O, and the
        # loop retries an unclaimed Intent on every tick. Ask whether an
        # Executor can take it and whether the rate window is open before
        # paying for resolution.
        idle = self._idle_executor()
        if idle is None:
            return
        now = self._now()
        if not self.rate_limiter.would_allow(now):
            self._record_rate_refusal(intent, now)
            return

        # Defence in depth: the proposal gate already refused what the scope
        # does not allow, but a resumed journal can carry open Intents created
        # before the envelope existed, and a window can close mid-Run.
        reason, pins = self._admit_intent(intent)
        if not reason:
            reason = self._rebind_reason(intent, pins)
        if reason:
            self._deny_intent(intent, reason)
            return
        if self._preflight_budget():
            return
        if not self._rate_allows(intent):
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
                {
                    "intent_id": intent.id,
                    "executor_id": session_id,
                    "task_kind": TaskKind.EXPLORE,
                    "at": now,
                },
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
        fact_candidates, fact_kept = _fact_context_counts(board.observations)
        self._record_truncation(
            "facts:bridge", fact_candidates, fact_kept, fact_candidates - fact_kept
        )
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
        # Store the advisory as structured blocks, not as the pre-rendered
        # fenced text. The graph renderer owns the fence for prompt output; a
        # stored block that already carries markers gets its own markers escaped
        # and can lose the closing one when it is truncated. ``description``
        # stays a single line so journal readers still see the gist.
        node = Node(
            id=node_id,
            run_id=self.id,
            kind=NodeKind.HINT,
            state=NodeState.ACTIVE,
            payload=_json_object(
                {
                    "description": _truncate(" ".join(prompt.action.split()), 512),
                    "source": "intentest.bridge",
                    "blocks": {
                        "action": prompt.action,
                        "evidence": list(prompt.evidence),
                        "context": list(prompt.context),
                    },
                }
            ),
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

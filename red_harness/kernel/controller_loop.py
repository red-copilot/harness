"""The controller loop: slot filling, hints, result intake and stopping."""

from __future__ import annotations

import os
import queue
import stat
from typing import Any, Optional

from ..core import Intent, IntentState, Node, NodeKind, NodeState
from ..intentest.scheduler import pick_open_intent, reason_allowed
from ..journal import RecordType, dataclass_dict
from . import objective as objective_module
from .controller_support import _json_object, _situation_signature, _truncate
from .controller_types import _DEFAULT_POLL_INTERVAL, _DEFAULT_STAGNATION_ROUNDS, ControllerError
from .entries import Entry


class _LoopMixin:
    """The controller loop: slot filling, hints, result intake and stopping."""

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
        # open Intent is claimed first, with a deterministic tie-break. A
        # failure count is not part of that order.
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

    # -- planner wake-up ---------------------------------------------------
    def _planner_has_new_input(self) -> bool:
        if _situation_signature(self.writer.board_snapshot()) != self.planned_situation:
            return True
        heartbeat = self.policy.exploration.planner_heartbeat
        if heartbeat <= 0 or self.last_planned_at is None:
            return False
        return (self._now() - self.last_planned_at).total_seconds() >= heartbeat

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
        root = os.path.realpath(self.dirs.root())
        path = os.path.join(root, clean)
        if os.path.commonpath([root, os.path.realpath(path)]) != root:
            raise ControllerError(f"hint file {relative!r} escapes the run directory")
        try:
            descriptor = os.open(
                path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0)
            )
        except FileNotFoundError:
            return
        except OSError as err:
            raise ControllerError(f"read hint file: {err}") from err
        try:
            info = os.fstat(descriptor)
            if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
                raise ControllerError("hint file must be a single-link regular file")
            with os.fdopen(descriptor, "rb") as handle:
                descriptor = -1
                data = handle.read(64 << 10)
        finally:
            if descriptor >= 0:
                os.close(descriptor)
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
